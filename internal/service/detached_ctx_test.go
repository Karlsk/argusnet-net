package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestDetachedTimeoutCtx 钉住后台写入上下文的三条性质：继承取值、不随父上下文取消、自带超时。
func TestDetachedTimeoutCtx(t *testing.T) {
	parent, cancelParent := context.WithCancel(traceCtx(t.Context(), "trace-detached"))
	defer cancelParent()

	ctx, cancel := detachedTimeoutCtx(parent, time.Minute)
	defer cancel()

	trace, _ := ctx.Value(ctxTraceKey{}).(string)
	require.Equal(t, "trace-detached", trace)
	deadline, timed := ctx.Deadline()
	require.True(t, timed)
	require.WithinDuration(t, time.Now().Add(time.Minute), deadline, 5*time.Second)

	// 父上下文结束（请求返回、排障超时）不波及派生上下文
	cancelParent()
	require.Equal(t, context.Canceled, parent.Err())
	require.NoError(t, ctx.Err())

	cancel()
	require.ErrorIs(t, ctx.Err(), context.Canceled)
}

// TestDetachedTimeoutCtx_FromFinishedParent 钉住父上下文已经结束时仍可派生：
// 后台协程可能在发起请求结束之后才被调度到。
func TestDetachedTimeoutCtx_FromFinishedParent(t *testing.T) {
	parent, cancelParent := context.WithTimeout(traceCtx(t.Context(), "trace-late"), time.Nanosecond)
	defer cancelParent()
	<-parent.Done()

	ctx, cancel := detachedTimeoutCtx(parent, time.Minute)
	defer cancel()

	trace, _ := ctx.Value(ctxTraceKey{}).(string)
	require.Equal(t, "trace-late", trace)
	require.NoError(t, ctx.Err())
}

// TestDetachedTimeoutCtx_Expires 钉住超时确实生效。
func TestDetachedTimeoutCtx_Expires(t *testing.T) {
	ctx, cancel := detachedTimeoutCtx(t.Context(), 20*time.Millisecond)
	defer cancel()

	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the detached context did not expire")
	}
	require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
}
