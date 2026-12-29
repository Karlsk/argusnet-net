package service

import (
	"context"
	"time"
)

// detachedWriteTimeout 是脱离请求生命周期的单次数据库写入的时限。
// 这类写入不随发起它的上下文取消，必须自带超时，才不会在数据库卡住时一直占着连接。
const detachedWriteTimeout = 5 * time.Second

// detachedTimeoutCtx 返回继承 parent 取值、不随 parent 取消或超时、并在 timeout 后结束的上下文。
// 用于后台任务和收尾落库：发起请求结束或排障超时后仍要把结果写完，同时保留链路追踪等取值。
// 调用方必须调用返回的 cancel 释放资源。
func detachedTimeoutCtx(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), timeout)
}
