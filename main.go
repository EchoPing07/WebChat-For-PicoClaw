package main

import (
	"bufio"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed index.html
var indexHTML embed.FS

var (
	port        = flag.Int("port", 9090, "Web UI port")
	host        = flag.String("host", "0.0.0.0", "Web UI host")
	picoclawBin = flag.String("bin", "/root/bin/picoclaw", "PicoClaw binary path")
	sessionFile = flag.String("session", "", "Session file path")
	sessionPath string
)

var (
	runningProcs = make(map[string]*exec.Cmd)
	procsMu      sync.RWMutex
)

type Message struct {
	Role    string     `json:"role"`
	Content string     `json:"content"`
	Tools   []ToolCall `json:"tools,omitempty"`
}

type ToolCall struct {
	Name string      `json:"name"`
	Args interface{} `json:"args,omitempty"`
}

func main() {
	flag.Parse()

	if *sessionFile == "" {
		home, _ := os.UserHomeDir()
		sessionPath = filepath.Join(home, ".picoclaw/workspace/sessions/cli_default.json")
	} else {
		sessionPath = *sessionFile
	}

	http.HandleFunc("/", handleIndex)
	http.HandleFunc("/session", handleGetSession)
	http.HandleFunc("/session/reset", handleResetSession)
	http.HandleFunc("/chat/stream", handleChatStream)
	http.HandleFunc("/chat/cancel", handleCancelChat)

	addr := fmt.Sprintf("%s:%d", *host, *port)
	fmt.Printf("🦞 WebChat for PicoClaw\n")
	fmt.Printf("📍 Listening on http://%s\n", addr)
	fmt.Printf("📁 Session: %s\n", sessionPath)
	fmt.Printf("🔧 PicoClaw: %s\n\n", *picoclawBin)

	log.Fatal(http.ListenAndServe(addr, nil))
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	content, err := fs.ReadFile(indexHTML, "index.html")
	if err != nil {
		http.Error(w, "Failed to load page: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(content)
}

func handleGetSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	messages := loadSession()
	json.NewEncoder(w).Encode(map[string]interface{}{"messages": messages})
}

func loadSession() []Message {
	data, err := os.ReadFile(sessionPath)
	if err != nil {
		return []Message{}
	}
	var session struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(data, &session); err != nil {
		return []Message{}
	}
	var messages []Message
	for _, raw := range session.Messages {
		var msg map[string]interface{}
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if msg["role"] == "tool" {
			continue
		}
		m := Message{
			Role:    getString(msg, "role"),
			Content: cleanContent(getString(msg, "content")),
		}
		if toolCalls, ok := msg["tool_calls"].([]interface{}); ok {
			for _, tc := range toolCalls {
				if tcMap, ok := tc.(map[string]interface{}); ok {
					if fn, ok := tcMap["function"].(map[string]interface{}); ok {
						name := getString(fn, "name")
						if name != "message" {
							var args interface{}
							if argStr, ok := fn["arguments"].(string); ok {
								json.Unmarshal([]byte(argStr), &args)
							}
							m.Tools = append(m.Tools, ToolCall{Name: name, Args: args})
						}
					}
				}
			}
		}
		if m.Role != "" && m.Content != "" {
			messages = append(messages, m)
		}
	}
	return messages
}

// 过滤 Warning 和小龙虾图标
func cleanContent(s string) string {
	lines := strings.Split(s, "\n")
	var cleaned []string
	for _, line := range lines {
		// 跳过 Warning 行
		if strings.HasPrefix(line, "Warning:") {
			continue
		}
		// 跳过小龙虾图标行
		if strings.TrimSpace(line) == "🦞" || strings.TrimSpace(line) == "🦭" {
			continue
		}
		cleaned = append(cleaned, line)
	}
	return strings.Join(cleaned, "\n")
}

func getString(m map[string]interface{}, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func handleResetSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	dir := filepath.Dir(sessionPath)
	os.MkdirAll(dir, 0755)
	err := os.WriteFile(sessionPath, []byte(`{"messages":[]}`), 0644)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func handleChatStream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("X-Accel-Buffering", "no")

	message := r.URL.Query().Get("message")
	streamID := r.URL.Query().Get("streamId")
	if message == "" {
		http.Error(w, "Message is required", http.StatusBadRequest)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming not supported", http.StatusInternalServerError)
		return
	}

	send := func(data map[string]interface{}) {
		jsonData, _ := json.Marshal(data)
		fmt.Fprintf(w, "data: %s\n\n", jsonData)
		flusher.Flush()
	}

	cmd := exec.Command(*picoclawBin, "agent")
	procsMu.Lock()
	runningProcs[streamID] = cmd
	procsMu.Unlock()

	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	stdin, _ := cmd.StdinPipe()

	if err := cmd.Start(); err != nil {
		send(map[string]interface{}{"type": "error", "text": err.Error()})
		return
	}

	stdin.Write([]byte(message + "\n"))
	stdin.Close()

	var currentBlock []string

	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			// 过滤 Warning 和小龙虾图标
			if line == "" || strings.HasPrefix(line, "Warning:") || line == "🦞" || line == "🦭" || strings.Contains(line, "Interactive mode") || line == "Goodbye!" {
				continue
			}
			currentBlock = append(currentBlock, line)
			send(map[string]interface{}{"type": "chunk", "text": line})
		}
	}()

	go func() {
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.Contains(line, "Tool call:") {
				parts := strings.SplitN(line, "Tool call: ", 2)
				if len(parts) > 1 {
					toolMatch := strings.Split(parts[1], "(")
					if len(toolMatch) > 0 {
						toolName := strings.TrimSpace(toolMatch[0])
						if toolName != "message" {
							send(map[string]interface{}{"type": "tool", "name": toolName})
						}
					}
				}
			}
		}
	}()

	cmd.Wait()
	reply := cleanContent(strings.Join(currentBlock, "\n"))
	send(map[string]interface{}{"type": "done", "reply": reply})

	procsMu.Lock()
	delete(runningProcs, streamID)
	procsMu.Unlock()
}

func handleCancelChat(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		StreamID string `json:"streamId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	procsMu.Lock()
	proc, ok := runningProcs[req.StreamID]
	if ok && proc.Process != nil {
		proc.Process.Kill()
		delete(runningProcs, req.StreamID)
	}
	procsMu.Unlock()
	json.NewEncoder(w).Encode(map[string]bool{"ok": ok})
}