package snapshot

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// ReservedDBName 是在线图逻辑 DB 的保留名，不能用作快照名。
	ReservedDBName = "default"

	// maxSnapshotNameBytes 是快照名的最大字节数，留出余量以适配 snapshots.name VARCHAR(255)。
	maxSnapshotNameBytes = 200

	// maxNameEchoBytes 是错误信息与日志中回显快照名的最大字节数。
	maxNameEchoBytes = 64
)

// ErrInvalidSnapshotName 表示快照名非法：为空、过长、不是合法 UTF-8、含控制字符或路径分隔符，或占用了在线图保留名。
// HTTP 层据此返回 400（CodeSnapshotBadRequest）。
var ErrInvalidSnapshotName = errors.New("invalid snapshot name")

// validateSnapshotName 校验快照名可安全用作逻辑 DB 名与 YAML 文件名，且不是在线图保留名。
// 入口方法必须先调用它再做任何读写，杜绝用快照名拼接出快照目录之外的路径。
func validateSnapshotName(name string) error {
	if name == ReservedDBName {
		return fmt.Errorf("%w: %s is reserved for the live graph", ErrInvalidSnapshotName, describeName(name))
	}
	return validateGraphName(name)
}

// validateGraphName 与 validateSnapshotName 规则相同，但允许保留名 default（Diff 用它表示在线图）。
func validateGraphName(name string) error {
	var reason string
	switch {
	case name == "":
		reason = "name is empty"
	case len(name) > maxSnapshotNameBytes:
		reason = fmt.Sprintf("name exceeds %d bytes", maxSnapshotNameBytes)
	case !utf8.ValidString(name):
		reason = "name is not valid UTF-8"
	case strings.ContainsFunc(name, unicode.IsControl):
		reason = "name contains control characters"
	case strings.ContainsAny(name, `/\`), name == ".", name == "..":
		reason = "name must be a single file name without path separators"
	}
	if reason == "" {
		return nil
	}
	return fmt.Errorf("%w: %s: %s", ErrInvalidSnapshotName, reason, describeName(name))
}

// isFileSafeName 判断名称拼接 ".yaml" 后是否仍是 snapDir 的直接子文件
// （非空、不含路径分隔符、也不是 "." 或 ".."）。只有满足条件的名称才能用于拼接文件路径。
func isFileSafeName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

// describeName 返回快照名的回显文本：带引号并转义控制字符与非法 UTF-8，超过 maxNameEchoBytes 的部分截断并以 … 标记。
// 快照名来自外部输入，写进错误信息和日志前必须先经过它。
func describeName(name string) string {
	if len(name) > maxNameEchoBytes {
		name = strings.ToValidUTF8(name[:maxNameEchoBytes], "") + "…"
	}
	return strconv.Quote(name)
}

// yamlPath 返回快照的 YAML 归档路径。未配置本地目录，或名称不能安全用作文件名时返回 ok=false，
// 调用方必须跳过文件操作，不得自行拼接路径。
func (sm *SnapshotManager) yamlPath(name string) (string, bool) {
	if sm.snapDir == "" || !isFileSafeName(name) {
		return "", false
	}
	return filepath.Join(sm.snapDir, name+".yaml"), true
}
