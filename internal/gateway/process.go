package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/agent-0key/agent-0key/internal/store"
)

// PIDInfo records the running gateway process metadata.
type PIDInfo struct {
	PID       int       `json:"pid"`
	Port      int       `json:"port"`
	StartedAt time.Time `json:"started_at"`
}

func PIDPath(s *store.Store) string      { return filepath.Join(s.Dir, "gateway.pid") }
func LogPath(s *store.Store) string      { return filepath.Join(s.Dir, "gateway.log") }
func ActivityPath(s *store.Store) string { return filepath.Join(s.Dir, "activity.jsonl") }

// WritePID writes the current process's PIDInfo to gateway.pid.
func WritePID(s *store.Store, info PIDInfo) error {
	b, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(PIDPath(s), append(b, '\n'), 0o600)
}

// ReadPID reads gateway.pid if present.
func ReadPID(s *store.Store) (*PIDInfo, error) {
	b, err := os.ReadFile(PIDPath(s))
	if err != nil {
		return nil, err
	}
	var info PIDInfo
	if err := json.Unmarshal(b, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// RemovePID deletes gateway.pid if it exists.
func RemovePID(s *store.Store) {
	_ = os.Remove(PIDPath(s))
}

// CheckHealth queries http://127.0.0.1:<port>/0key/health.
func CheckHealth(port int) (*HealthInfo, error) {
	if port <= 0 {
		port = store.DefaultGatewayPort
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/0key/health", port))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("health check returned status %d", resp.StatusCode)
	}
	var info HealthInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, err
	}
	if !info.OK {
		return nil, errors.New("gateway reported not ok")
	}
	return &info, nil
}

// StopProcess sends SIGTERM to the PID recorded in gateway.pid and waits briefly.
func StopProcess(s *store.Store) error {
	info, err := ReadPID(s)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("gateway is not running (no pid file)")
		}
		return err
	}
	proc, err := os.FindProcess(info.PID)
	if err != nil {
		RemovePID(s)
		return err
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		RemovePID(s)
		return fmt.Errorf("failed to stop pid %d: %w", info.PID, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := proc.Signal(syscall.Signal(0)); err != nil {
			RemovePID(s)
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("gateway pid %d did not exit within 5s", info.PID)
}

// Serve runs the gateway HTTP server on 127.0.0.1:<port> until ctx is canceled.
func Serve(ctx context.Context, s *store.Store, opts Options) error {
	return ServeGateway(ctx, s, New(s, opts))
}

// ServeGateway runs a pre-configured Gateway on 127.0.0.1:<port> until ctx is canceled.
func ServeGateway(ctx context.Context, s *store.Store, gw *Gateway) error {
	addr := fmt.Sprintf("127.0.0.1:%d", gw.Port())
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", addr, err)
	}

	_ = WritePID(s, PIDInfo{
		PID:       os.Getpid(),
		Port:      gw.Port(),
		StartedAt: gw.StartedAt(),
	})
	defer RemovePID(s)

	srv := &http.Server{
		Handler:           gw.Handler(),
		ReadHeaderTimeout: 30 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		return err
	}
}
