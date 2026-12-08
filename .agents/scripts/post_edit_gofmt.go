//go:build ignore

package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type postToolInput struct {
	Error    string `json:"error"`
	ToolCall struct {
		Name string `json:"name"`
		Args struct {
			Path string `json:"Path"`
		} `json:"args"`
	} `json:"toolCall"`
}

func main() {
	raw, _ := io.ReadAll(os.Stdin)
	var in postToolInput
	if err := json.Unmarshal(raw, &in); err == nil && in.Error == "" {
		path := strings.TrimSpace(in.ToolCall.Args.Path)
		if strings.EqualFold(filepath.Ext(path), ".go") {
			if _, statErr := os.Stat(path); statErr == nil {
				_ = exec.Command("gofmt", "-w", path).Run()
			}
		}
	}
	_, _ = os.Stdout.WriteString("{}\n")
}
