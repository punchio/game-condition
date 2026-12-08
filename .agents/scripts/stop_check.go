//go:build ignore

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type stopInput struct {
	TerminationReason  string `json:"terminationReason"`
	ContinuationActive bool   `json:"continuationActive"`
	Cwd                string `json:"cwd"`
}

type stopOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason,omitempty"`
}

func emit(out stopOutput) {
	data, err := json.Marshal(out)
	if err != nil {
		_, _ = os.Stdout.WriteString(`{"decision":"allow"}` + "\n")
		return
	}
	_, _ = os.Stdout.Write(append(data, '\n'))
}

func hasModifiedGoFiles(repoDir string) bool {
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = repoDir
	out, err := cmd.Output()
	if err != nil {
		// Fallback to checking if git is unavailable.
		return true
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if len(line) < 4 {
			continue
		}
		path := strings.TrimSpace(line[3:])
		if idx := strings.LastIndex(path, " -> "); idx >= 0 {
			path = strings.TrimSpace(path[idx+4:])
		}
		path = strings.Trim(path, `"`)
		if strings.HasSuffix(path, ".go") && !strings.HasPrefix(path, ".agents/") {
			return true
		}
	}
	return false
}

func main() {
	raw, _ := io.ReadAll(os.Stdin)
	var in stopInput
	if err := json.Unmarshal(raw, &in); err != nil {
		emit(stopOutput{Decision: "allow"})
		return
	}
	if in.TerminationReason != "NO_TOOL_CALL" || in.ContinuationActive {
		emit(stopOutput{Decision: "allow"})
		return
	}

	repoDir := strings.TrimSpace(in.Cwd)
	if repoDir == "" {
		repoDir, _ = filepath.Abs("..")
	}
	if !hasModifiedGoFiles(repoDir) {
		emit(stopOutput{Decision: "allow"})
		return
	}

	var issues []string

	gofmtCmd := exec.Command("gofmt", "-l", ".")
	gofmtCmd.Dir = repoDir
	if out, err := gofmtCmd.Output(); err == nil {
		if unformatted := strings.TrimSpace(string(out)); unformatted != "" {
			issues = append(issues, fmt.Sprintf("Unformatted Go files (gofmt -l .):\n%s", unformatted))
		}
	}

	vetCmd := exec.Command("go", "vet", "./...")
	vetCmd.Dir = repoDir
	var vetBuf bytes.Buffer
	vetCmd.Stdout = &vetBuf
	vetCmd.Stderr = &vetBuf
	if err := vetCmd.Run(); err != nil {
		issues = append(issues, fmt.Sprintf("go vet ./... failed:\n%s", strings.TrimSpace(vetBuf.String())))
	}

	if len(issues) > 0 {
		emit(stopOutput{
			Decision: "continue",
			Reason:   "Repository Go quality gate failed before stopping:\n\n" + strings.Join(issues, "\n\n"),
		})
		return
	}
	emit(stopOutput{Decision: "allow"})
}
