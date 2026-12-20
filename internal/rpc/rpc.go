// Package rpc 最小 JSON-RPC 客户端：eth_call / gasPrice / nonce / 广播 / 回执 / chainId。
//
// 多节点按序轮换：网络级失败自动切下一个 RPC 节点重试，全部失败才报错；
// 服务端返回的 JSON-RPC error（RpcError）不参与轮换，直接上抛，交由调用方区分。
package rpc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"time"

	"dtclient/internal/config"
)

// RpcError JSON-RPC 响应里的 error 字段（非网络错误）。
type RpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

func (e *RpcError) Error() string {
	if e.Data != "" {
		return fmt.Sprintf("rpc error %d: %s data:%s", e.Code, e.Message, e.Data)
	}
	return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message)
}

// Rpc 客户端。
type Rpc struct {
	urls   []string
	cur    int
	client *http.Client
}

// New 构造客户端。
func New() *Rpc {
	return &Rpc{
		urls:   config.RPCURLs,
		client: &http.Client{Timeout: time.Duration(config.RPCTimeoutSec) * time.Second},
	}
}

type rpcReq struct {
	JSONRPC string        `json:"jsonrpc"`
	ID      int           `json:"id"`
	Method  string        `json:"method"`
	Params  []interface{} `json:"params"`
}

type rpcResp struct {
	Result json.RawMessage `json:"result"`
	Error  *RpcError       `json:"error"`
}

func (r *Rpc) post(url, method string, params []interface{}) (json.RawMessage, error) {
	body, _ := json.Marshal(rpcReq{JSONRPC: "2.0", ID: 1, Method: method, Params: params})
	httpResp, err := r.client.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()
	raw, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return nil, err
	}
	var resp rpcResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("解析 RPC 响应失败: %w", err)
	}
	if resp.Error != nil {
		return nil, resp.Error
	}
	return resp.Result, nil
}

// Call 带节点轮换的调用：网络异常换节点重试，服务端 RpcError 直接上抛。
func (r *Rpc) Call(method string, params []interface{}) (json.RawMessage, error) {
	var lastErr error
	for i := 0; i < len(r.urls); i++ {
		res, err := r.post(r.urls[r.cur], method, params)
		if err == nil {
			return res, nil
		}
		if _, ok := err.(*RpcError); ok {
			return nil, err
		}
		lastErr = err
		r.cur = (r.cur + 1) % len(r.urls)
	}
	return nil, fmt.Errorf("所有 RPC 节点都失败: %w", lastErr)
}

// callString 取字符串型 result（去掉外层引号）。
func (r *Rpc) callString(method string, params []interface{}) (string, error) {
	res, err := r.Call(method, params)
	if err != nil {
		return "", err
	}
	var s string
	if err := json.Unmarshal(res, &s); err != nil {
		return "", err
	}
	return s, nil
}

// Dial 连上首个 chainId 匹配的节点并把游标定到该节点。
func (r *Rpc) Dial() (string, error) {
	var lastErr error
	for i, url := range r.urls {
		res, err := r.post(url, "eth_chainId", []interface{}{})
		if err != nil {
			lastErr = err
			continue
		}
		var s string
		_ = json.Unmarshal(res, &s)
		id, _ := strconv.ParseInt(trimHex(s), 16, 64)
		if id != config.ChainID {
			lastErr = fmt.Errorf("chainId 不匹配 %s: 远端=%d 期望=%d", url, id, config.ChainID)
			continue
		}
		r.cur = i
		return url, nil
	}
	return "", fmt.Errorf("无可用节点（链 ID 校验全部失败）: %w", lastErr)
}

// ChainID 当前链 ID。
func (r *Rpc) ChainID() (int64, error) {
	s, err := r.callString("eth_chainId", []interface{}{})
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(trimHex(s), 16, 64)
}

// GasPrice eth_gasPrice。
func (r *Rpc) GasPrice() (*big.Int, error) {
	s, err := r.callString("eth_gasPrice", []interface{}{})
	if err != nil {
		return nil, err
	}
	return hexToBig(s)
}

// GetTransactionCount 取 nonce，block 传 "pending"/"latest"。
func (r *Rpc) GetTransactionCount(addr, block string) (uint64, error) {
	s, err := r.callString("eth_getTransactionCount", []interface{}{addr, block})
	if err != nil {
		return 0, err
	}
	bi, err := hexToBig(s)
	if err != nil {
		return 0, err
	}
	return bi.Uint64(), nil
}

// CallContract eth_call（latest）。
func (r *Rpc) CallContract(to, data string) (string, error) {
	return r.callString("eth_call", []interface{}{map[string]string{"to": to, "data": data}, "latest"})
}

// SendRawTransaction 广播已签名交易，返回节点给的 txHash。
func (r *Rpc) SendRawTransaction(rawHex string) (string, error) {
	return r.callString("eth_sendRawTransaction", []interface{}{rawHex})
}

// Receipt 交易回执（只取需要的字段）。
type Receipt struct {
	Status          string `json:"status"`
	TransactionHash string `json:"transactionHash"`
	GasUsed         string `json:"gasUsed"`
}

// OK 回执 status==0x1。
func (rc *Receipt) OK() bool { return rc != nil && rc.Status == "0x1" }

// GetTransactionReceipt 未出块返回 (nil,nil)。
func (r *Rpc) GetTransactionReceipt(txHash string) (*Receipt, error) {
	res, err := r.Call("eth_getTransactionReceipt", []interface{}{txHash})
	if err != nil {
		return nil, err
	}
	if bytes.Equal(res, []byte("null")) {
		return nil, nil
	}
	var rc Receipt
	if err := json.Unmarshal(res, &rc); err != nil {
		return nil, err
	}
	return &rc, nil
}

func trimHex(s string) string {
	if len(s) >= 2 && (s[:2] == "0x" || s[:2] == "0X") {
		return s[2:]
	}
	return s
}

func hexToBig(s string) (*big.Int, error) {
	h := trimHex(s)
	if h == "" {
		return big.NewInt(0), nil
	}
	v, ok := new(big.Int).SetString(h, 16)
	if !ok {
		return nil, fmt.Errorf("hex 解析失败: %q", s)
	}
	return v, nil
}
