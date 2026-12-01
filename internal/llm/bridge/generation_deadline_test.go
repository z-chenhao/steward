package bridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/z-chenhao/assistant/internal/llm"
)

func TestGenerationDeadlinePhases(t *testing.T) {
	const endpoint = "http://provider.test/v1"
	const chunk = "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"fixture text\"},\"finish_reason\":null}]}\n\n"
	const finish = "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	cases := []struct {
		name   string
		status int
		wait   time.Duration
		phases []string
	}{
		{"header-timeout", 0, 30 * time.Second, []string{"started", "header_timeout", "error"}},
		{"idle-timeout", http.StatusOK, 90 * time.Second, []string{"started", "headers", "stream_idle_timeout"}},
		{"error-body-idle-timeout", http.StatusBadRequest, 90 * time.Second, []string{"started", "headers", "stream_idle_timeout"}},
		{"streaming-generation-deadline", http.StatusOK, 180 * time.Second, []string{"started", "headers", "first_body", "first_text", "generation_deadline"}},
		{"slow-first-body", http.StatusOK, 32 * time.Second, []string{"started", "headers", "first_body", "first_text", "stream_terminal"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var requests, canceled atomic.Int32
				peer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/v1/models" {
						_, _ = io.WriteString(w, `{"data":[{"id":"fixture-model"}]}`)
						return
					}
					if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
						t.Errorf("unexpected provider request %s %s", r.Method, r.URL.Path)
						http.NotFound(w, r)
						return
					}
					requests.Add(1)
					if _, err := io.Copy(io.Discard, r.Body); err != nil {
						t.Error(err)
						return
					}
					flusher := w.(http.Flusher)
					if tc.status != 0 {
						w.Header().Set("Content-Type", "text/event-stream")
						w.WriteHeader(tc.status)
						flusher.Flush()
					}
					switch tc.name {
					case "slow-first-body":
						time.Sleep(32 * time.Second)
						_, _ = io.WriteString(w, chunk+finish)
						return
					case "streaming-generation-deadline":
						_, _ = io.WriteString(w, chunk)
						flusher.Flush()
						ticker := time.NewTicker(10 * time.Second)
						defer ticker.Stop()
						for r.Context().Err() == nil {
							select {
							case <-ticker.C:
								_, _ = io.WriteString(w, chunk)
								flusher.Flush()
							case <-r.Context().Done():
							}
						}
					default:
						<-r.Context().Done()
					}
					canceled.Add(1)
				})
				transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
					local, remote := net.Pipe()
					go func() { _ = http.Serve(&generationPipeListener{remote}, peer) }()
					return local, nil
				}}
				defer transport.CloseIdleConnections()
				var out bytes.Buffer
				server := Server{out: &out, HTTPClient: &http.Client{Transport: transport}}
				request := generationRequest{Connection: llm.Connection{Endpoint: endpoint}, Observe: true,
					GenerationRequest: llm.GenerationRequest{GenerationID: "generation", RunID: "run", SessionID: "run",
						Snapshot: llm.Snapshot{SnapshotID: "snapshot", ProviderKind: "openai_compatible", WireAPI: "openai_completions", EndpointHash: endpointHash(endpoint), ModelID: "fixture-model", ContextWindow: 8192, MaxOutputTokens: 1024, Compatibility: llm.Compatibility{ToolResultFormat: "openai"}},
						Messages: []llm.Message{{Role: "user", Text: "hello"}}}}
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute+5*time.Second)
				defer cancel()
				start := time.Now()
				server.generate(ctx, request, &job{})
				elapsed := time.Since(start)
				synctest.Wait()
				if elapsed != tc.wait || requests.Load() != 1 {
					t.Fatalf("generation finished after %v with %d requests, want %v and one request", elapsed, requests.Load(), tc.wait)
				}
				var phases []string
				var headers, firstBody llm.Dispatch
				var terminal []llm.GenerationEvent
				scanner := bufio.NewScanner(&out)
				for scanner.Scan() {
					var f frame
					if err := json.Unmarshal(scanner.Bytes(), &f); err != nil {
						t.Fatal(err)
					}
					if f.Method == "generation.observation" {
						var d llm.Dispatch
						if err := json.Unmarshal(f.Params, &d); err != nil {
							t.Fatal(err)
						}
						phases = append(phases, d.Phase)
						if d.Phase == "headers" {
							headers = d
						}
						if d.Phase == "first_body" {
							firstBody = d
						}
					} else {
						var e llm.GenerationEvent
						if err := json.Unmarshal(f.Params, &e); err != nil {
							t.Fatal(err)
						}
						if e.Kind == "error" || e.Kind == "completed" {
							terminal = append(terminal, e)
						}
					}
				}
				if err := scanner.Err(); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(phases, tc.phases) || len(terminal) != 1 || headers.HTTPStatus != tc.status {
					t.Fatalf("status %d, phases %v, terminal %v", headers.HTTPStatus, phases, terminal)
				}
				if tc.name == "slow-first-body" {
					if terminal[0].Kind != "completed" || firstBody.At-headers.At <= (30*time.Second).Microseconds() {
						t.Fatal("valid delayed body did not complete after the header deadline", terminal[0], firstBody.At-headers.At)
					}
					return
				}
				if terminal[0].Kind != "error" || terminal[0].ErrorCode != "PROVIDER_UNAVAILABLE" || canceled.Load() != 1 {
					t.Fatal("timeout did not cancel exactly one request", terminal[0], canceled.Load())
				}
				models, err := server.catalog(ctx, request.Connection)
				if err != nil || len(models) != 1 || models[0].ModelID != "fixture-model" {
					t.Fatal("catalog failed after generation cancellation", models, err)
				}
			})
		})
	}
}

type generationPipeListener struct{ conn net.Conn }

func (l *generationPipeListener) Accept() (net.Conn, error) {
	conn := l.conn
	if conn == nil {
		return nil, net.ErrClosed
	}
	l.conn = nil
	return conn, nil
}

func (*generationPipeListener) Close() error { return nil }
func (*generationPipeListener) Addr() net.Addr {
	return &net.UnixAddr{Name: "provider.test", Net: "pipe"}
}
