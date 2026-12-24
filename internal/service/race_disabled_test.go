//go:build !race

package service

// raceDetectorEnabled 报告测试是否开着竞态检测：开着时耗时会成倍变慢，耗时的上限不再断言。
const raceDetectorEnabled = false
