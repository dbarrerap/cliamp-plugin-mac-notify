package main

import (
	"encoding/json"

	"github.com/dbarrerap/cliamp-plugin-mac-notify/internal/macnotify"
	cliamp "github.com/dbarrerap/cliamp-plugin-mac-notify/sdk"
)

func main() {}

func init() {
	h := macnotify.New(sdkHost{})
	cliamp.Handle = func(method string, params json.RawMessage) (any, error) {
		return h.Handle(method, params)
	}
}

type sdkHost struct{}

func (sdkHost) Call(method string, params, result any) error {
	return cliamp.Call(method, params, result)
}
