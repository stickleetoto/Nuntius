package jsonrpc

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestParse(t *testing.T) {
	for text, want := range map[string]struct {
		code int
		id   string
	}{
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`:                {0, "1"},
		`{"jsonrpc":"2.0","id":9007199254740993,"method":"ping"}`: {0, "9007199254740993"},
		`{"jsonrpc":"2.0","id":"a","method":"ping"}`:              {0, `"a"`},
		`{"jsonrpc":"2.0","method":"notifications/x"}`:            {0, ""},
		`{"jsonrpc":"2.0","id":1`:                                 {CodeParse, ""},
		``:                                                        {CodeParse, ""},
		`{} {}`:                                                   {CodeParse, ""},
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`:              {CodeInvalidRequest, ""},
		`null`: {CodeInvalidRequest, ""},
		`{"jsonrpc":"2.0","id":null,"method":"ping"}`:                 {CodeInvalidRequest, ""},
		`{"jsonrpc":"2.0","id":1.5,"method":"ping"}`:                  {CodeInvalidRequest, ""},
		`{"jsonrpc":"2.0","id":{"a":1},"method":"ping"}`:              {CodeInvalidRequest, ""},
		`{"jsonrpc":"1.0","id":2,"method":"ping"}`:                    {CodeInvalidRequest, "2"},
		`{"jsonrpc":"2.0","id":3}`:                                    {CodeInvalidRequest, "3"},
		`{"jsonrpc":"2.0","id":4,"method":["ping"],"params":{"a":1}}`: {CodeInvalidRequest, ""},
	} {
		request, problem := Parse([]byte(text))
		code := 0
		if problem != nil {
			code = problem.Code
		}
		if code != want.code || string(request.ID) != want.id {
			t.Errorf("%s: code %d, ID %s", text, code, request.ID)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x"}}`))
	f.Add([]byte(`{"id":null}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		request, problem := Parse(data)
		if problem != nil {
			return
		}
		again, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		second, problem := Parse(again)
		if problem != nil || second.Method != request.Method || !bytes.Equal(second.ID, request.ID) {
			t.Fatalf("%q became %q", data, again)
		}
	})
}
