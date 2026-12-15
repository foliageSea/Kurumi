package mcpserver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// RunStdioBridge bridges newline-delimited JSON-RPC 2.0 MCP messages on stdin/stdout
// to a running Kurumi Streamable HTTP MCP endpoint.
func RunStdioBridge(endpointURL, authToken string, in io.Reader, out io.Writer) error {
	endpointURL = strings.TrimSpace(endpointURL)
	if endpointURL == "" {
		return fmt.Errorf("MCP endpoint URL 不能为空")
	}
	authToken = strings.TrimSpace(authToken)

	client := &http.Client{Timeout: 30 * time.Second}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 32*1024*1024)

	var sessionID string

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}

		// Extract ID best-effort so transport errors can still produce valid JSON-RPC replies.
		var probe struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(line, &probe)
		isNotif := len(probe.ID) == 0 || string(probe.ID) == "null"

		req, err := http.NewRequest(http.MethodPost, endpointURL, bytes.NewReader(line))
		if err != nil {
			if !isNotif {
				_ = writeLineJSON(out, rpcResponse{
					JSONRPC: "2.0",
					ID:      probe.ID,
					Error:   &rpcError{Code: errCodeServer, Message: err.Error()},
				})
			}
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if authToken != "" {
			req.Header.Set("Authorization", "Bearer "+authToken)
		}
		if sessionID != "" {
			req.Header.Set("Mcp-Session-Id", sessionID)
		}

		resp, err := client.Do(req)
		if err != nil {
			if !isNotif {
				_ = writeLineJSON(out, rpcResponse{
					JSONRPC: "2.0",
					ID:      probe.ID,
					Error: &rpcError{
						Code:    errCodeServer,
						Message: fmt.Sprintf("无法连接到本地 Kurumi MCP 服务 (%s)，请确认 Kurumi 已运行并在「设置 → AI MCP」中启用服务: %v", endpointURL, err),
					},
				})
			}
			continue
		}

		if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
			sessionID = sid
		}
		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
			continue
		}
		if readErr != nil {
			if !isNotif {
				_ = writeLineJSON(out, rpcResponse{
					JSONRPC: "2.0",
					ID:      probe.ID,
					Error:   &rpcError{Code: errCodeServer, Message: fmt.Sprintf("读取 MCP 响应失败: %v", readErr)},
				})
			}
			continue
		}

		compact := bytes.TrimSpace(respBody)
		if len(compact) == 0 {
			if !isNotif && resp.StatusCode >= 400 {
				_ = writeLineJSON(out, rpcResponse{
					JSONRPC: "2.0",
					ID:      probe.ID,
					Error:   &rpcError{Code: errCodeServer, Message: fmt.Sprintf("Kurumi MCP 返回 HTTP %d", resp.StatusCode)},
				})
			}
			continue
		}

		// Ensure single-line JSON output per MCP stdio framing rules.
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, compact); err == nil {
			_, _ = out.Write(compacted.Bytes())
			_, _ = out.Write([]byte("\n"))
		} else if !isNotif {
			_ = writeLineJSON(out, rpcResponse{
				JSONRPC: "2.0",
				ID:      probe.ID,
				Error:   &rpcError{Code: errCodeServer, Message: fmt.Sprintf("Kurumi MCP 返回 HTTP %d: %s", resp.StatusCode, string(compact))},
			})
		}
	}
	return scanner.Err()
}

func writeLineJSON(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}
