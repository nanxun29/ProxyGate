package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/caddyserver/caddy/v2"
)

// CertEvent 由 Caddy 证书事件转换而来，用于驱动证书状态机。
type CertEvent struct {
	// Event 取值：obtaining / obtained / failed。
	Event      string
	Identifier string
	Issuer     string
	Error      string
	CertPath   string
	Renewal    bool
}

// CertEventSink 证书事件接收器。
type CertEventSink func(CertEvent)

var (
	sinkMu sync.RWMutex
	sink   CertEventSink
)

// SetCertEventSink 注册证书事件接收器（由 main 在启动时注入）。
func SetCertEventSink(f CertEventSink) {
	sinkMu.Lock()
	defer sinkMu.Unlock()
	sink = f
}

func init() {
	caddy.RegisterModule(eventsHandler{})
	caddy.RegisterModule(logWriter{})
}

// /* ---------- Caddy events 处理器模块 ---------- */

type eventsHandler struct{}

// CaddyModule 实现 caddy.Module。
func (eventsHandler) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "events.handlers.proxygate",
		New: func() caddy.Module { return new(eventsHandler) },
	}
}

// Handle 实现 events.Handler：把 cert_* 事件转发给业务层。
func (eventsHandler) Handle(_ context.Context, e caddy.Event) error {
	if e.Data == nil {
		return nil
	}
	evt := CertEvent{Event: strings.TrimPrefix(e.Name(), "cert_")}
	if v, ok := e.Data["identifier"].(string); ok {
		evt.Identifier = v
	}
	if v, ok := e.Data["issuer"].(string); ok {
		evt.Issuer = v
	}
	if v, ok := e.Data["certificate_path"].(string); ok {
		evt.CertPath = v
	}
	if v, ok := e.Data["renewal"].(bool); ok {
		evt.Renewal = v
	}
	switch errVal := e.Data["error"].(type) {
	case string:
		evt.Error = errVal
	case error:
		if errVal != nil {
			evt.Error = errVal.Error()
		}
	case []string:
		evt.Error = strings.Join(errVal, "; ")
	}
	if evt.Error == "" {
		if raw, ok := e.Data["issuers"]; ok {
			evt.Error = fmt.Sprintf("%v", raw)
		}
	}

	sinkMu.RLock()
	fn := sink
	sinkMu.RUnlock()
	if fn != nil && evt.Identifier != "" {
		fn(evt)
	}
	return nil
}

// /* ---------- Caddy 日志 writer 模块 ---------- */

type logWriter struct {
	// Path 日志文件路径。
	Path string `json:"path,omitempty"`
}

// CaddyModule 实现 caddy.Module。
func (logWriter) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "caddy.logging.writers.proxygate",
		New: func() caddy.Module { return new(logWriter) },
	}
}

// String 实现 fmt.Stringer。
func (w logWriter) String() string { return "proxygate" }

// WriterKey 实现 caddy.WriterOpener。
func (w logWriter) WriterKey() string {
	if w.Path == "" {
		return "proxygate"
	}
	return "proxygate:" + w.Path
}

// OpenWriter 实现 caddy.WriterOpener。
func (w logWriter) OpenWriter() (io.WriteCloser, error) {
	path := w.Path
	if path == "" {
		return nil, fmt.Errorf("未配置日志文件路径")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return nil, err
	}
	return &rotatingFile{file: f, path: path}, nil
}

// rotatingFile 简单的大小轮转写入器，避免日志无限增长。
type rotatingFile struct {
	mu   sync.Mutex
	file *os.File
	path string
	size int64
}

const maxLogSize = 20 << 20 // 20 MiB

func (r *rotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size == 0 {
		if st, err := r.file.Stat(); err == nil {
			r.size = st.Size()
		}
	}
	if r.size+int64(len(p)) > maxLogSize {
		_ = r.file.Close()
		_ = os.Remove(r.path + ".2")
		_ = os.Rename(r.path+".1", r.path+".2")
		_ = os.Rename(r.path, r.path+".1")
		f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
		if err != nil {
			return 0, err
		}
		r.file = f
		r.size = 0
	}
	n, err := r.file.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *rotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.file.Close()
}
