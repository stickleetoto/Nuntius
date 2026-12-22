// Package jsonrpc holds the JSON-RPC 2.0 messages of both MCP servers.
package jsonrpc

import (
	"encoding/json"
	"regexp"
)

const (
	CodeParse          = -32700
	CodeInvalidRequest = -32600
	CodeUnknownMethod  = -32601
	CodeInvalidParams  = -32602
)

// Request is a request, or a notification when it has no ID.
type Request struct {
	JSONRPC string `json:"jsonrpc"`
	// ID stays as it was received, so large numbers keep every digit.
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

var integer = regexp.MustCompile(`^-?[0-9]{1,20}$`)

// Parse reads one message. MCP allows only strings and integers as ID. After an
// error the request holds the ID if there was a valid one.
func Parse(data []byte) (Request, *Error) {
	var r Request
	if !json.Valid(data) {
		return r, &Error{Code: CodeParse, Message: "parse error"}
	}
	invalid := &Error{Code: CodeInvalidRequest, Message: "invalid request"}
	if json.Unmarshal(data, &r) != nil {
		return Request{}, invalid
	}
	if r.ID != nil && r.ID[0] != '"' && !integer.Match(r.ID) {
		r.ID = nil
		return r, invalid
	}
	if r.JSONRPC != "2.0" || r.Method == "" {
		return r, invalid
	}
	return r, nil
}

func Success(id json.RawMessage, result any) Response {
	return Response{JSONRPC: "2.0", ID: id, Result: result}
}

func Failure(id json.RawMessage, e Error) Response {
	return Response{JSONRPC: "2.0", ID: id, Error: &e}
}
