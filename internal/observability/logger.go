package observability

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
)

// ANSI 颜色码
const (
	colorReset  = "\033[0m"
	colorDim    = "\033[2m"
	colorCyan   = "\033[36m"
	colorYellow = "\033[33m"
	colorRed    = "\033[31m"
	colorBold   = "\033[1m"
)

// ColorHandler 是一个带颜色输出的 slog.Handler，零额外依赖。
// 格式：<time> <LEVEL> <message> <key=value ...>
type ColorHandler struct {
	mu  sync.Mutex
	out io.Writer
	lvl slog.Level
}

// NewColorHandler 创建彩色日志处理器。
// 建议在 main() 最顶部调用一次 slog.SetDefault(slog.New(NewColorHandler(os.Stderr, slog.LevelDebug)))。
func NewColorHandler(out io.Writer, minLevel slog.Level) *ColorHandler {
	if out == nil {
		out = os.Stderr
	}
	return &ColorHandler{out: out, lvl: minLevel}
}

func (h *ColorHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.lvl
}

func (h *ColorHandler) Handle(_ context.Context, r slog.Record) error {
	var buf bytes.Buffer

	// 时间（灰色）
	buf.WriteString(colorDim)
	buf.WriteString(r.Time.Format("2006/01/02 15:04:05"))
	buf.WriteString(colorReset)
	buf.WriteByte(' ')

	// 级别（带颜色）
	switch r.Level {
	case slog.LevelDebug:
		buf.WriteString(colorDim + "DBG" + colorReset)
	case slog.LevelInfo:
		buf.WriteString(colorCyan + "INF" + colorReset)
	case slog.LevelWarn:
		buf.WriteString(colorYellow + colorBold + "WRN" + colorReset)
	case slog.LevelError:
		buf.WriteString(colorRed + colorBold + "ERR" + colorReset)
	default:
		buf.WriteString(fmt.Sprintf("L%02d", r.Level))
	}
	buf.WriteByte(' ')

	// 消息
	buf.WriteString(r.Message)

	// 附加字段 key=value
	r.Attrs(func(a slog.Attr) bool {
		buf.WriteByte(' ')
		buf.WriteString(colorDim)
		buf.WriteString(a.Key)
		buf.WriteString("=")
		buf.WriteString(colorReset)
		buf.WriteString(fmt.Sprintf("%v", a.Value.Any()))
		return true
	})

	buf.WriteByte('\n')

	h.mu.Lock()
	_, err := h.out.Write(buf.Bytes())
	h.mu.Unlock()
	return err
}

func (h *ColorHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	// 简单实现：不支持预置字段（满足当前项目需求）
	_ = attrs
	return h
}

func (h *ColorHandler) WithGroup(name string) slog.Handler {
	_ = name
	return h
}
