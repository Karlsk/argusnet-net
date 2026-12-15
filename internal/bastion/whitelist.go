// Package bastion 实现面向 AI/MCP 的华为设备受控只读 SSH 网关、连接池与白名单。
package bastion

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	// ErrCommandBlocked 表示命令未通过华为只读白名单校验（映射 400061）。
	ErrCommandBlocked = errors.New("bastion: command blocked by readonly whitelist")
	// ErrPrivilegeDenied 表示设备绑定凭据权限不满足只读约束（映射 403062）。
	ErrPrivilegeDenied = errors.New("bastion: credential privilege level denied")
	// ErrCredentialNotFound 表示目标设备未绑定有效 SSH 凭据（映射 404061）。
	ErrCredentialNotFound = errors.New("bastion: ssh credential not found")
	// ErrDeviceOrIPNotFound 表示目标设备不存在或无可用管理 IP（映射 404062）。
	ErrDeviceOrIPNotFound = errors.New("bastion: device or management ip not found")
	// ErrDeviceBusy 表示单设备有界队列已满（映射 429061）。
	ErrDeviceBusy = errors.New("bastion: device queue is full")
	// ErrQueueTimeout 表示单设备排队等待超时（映射 429061）。
	ErrQueueTimeout = errors.New("bastion: queue wait timeout")
	// ErrSSHExecutionFailed 表示 SSH 连接中断或命令执行超时（映射 500061，须设 skip_global_cb）。
	ErrSSHExecutionFailed = errors.New("bastion: ssh execution failed")
)

var forbiddenSubstrings = []string{
	"\r", "\n", "\x00", ";", "&&", "||", "`", "$(", ">", "<",
}

var forbiddenKeywords = map[string]struct{}{
	"system-view":    {},
	"undo":           {},
	"reset":          {},
	"reboot":         {},
	"save":           {},
	"commit":         {},
	"delete":         {},
	"format":         {},
	"shutdown":       {},
	"debugging":      {},
	"stelnet":        {},
	"telnet":         {},
	"ftp":            {},
	"tftp":           {},
	"sftp":           {},
	"upgrade":        {},
	"startup":        {},
	"patch":          {},
	"rollback":       {},
	"screen-length":  {},
	"user-interface": {},
	"quit":           {},
	"return":         {},
	"sysname":        {},
}

var allowedPipeVerbs = map[string]struct{}{
	"include": {},
	"exclude": {},
	"begin":   {},
	"section": {},
}

// ValidateHuaweiReadonlyCommand 对华为 VRPv8 CLI 命令执行严格的只读白名单、防注入、
// 大表无过滤保护与 ping/tracert 发包上限校验。
// 返回规范化后的命令文本、是否为探测命令（ping/tracert -> 放宽超时至 15s）及校验错误。
func ValidateHuaweiReadonlyCommand(rawCmd string) (string, bool, error) {
	// 1. 原始串防多行、命令拼接与重定向注入
	for _, bad := range forbiddenSubstrings {
		if strings.Contains(rawCmd, bad) {
			return "", false, fmt.Errorf("%w: forbidden sequence %q", ErrCommandBlocked, bad)
		}
	}

	trimmed := strings.TrimSpace(rawCmd)
	if trimmed == "" {
		return "", false, fmt.Errorf("%w: empty command", ErrCommandBlocked)
	}

	// 2. 按管道切分并校验每段合法性
	segments := strings.Split(trimmed, "|")
	normSegments := make([]string, 0, len(segments))
	var mainTokens []string

	for idx, seg := range segments {
		tokens := strings.Fields(seg)
		if len(tokens) == 0 {
			return "", false, fmt.Errorf("%w: empty pipe segment", ErrCommandBlocked)
		}
		for _, tok := range tokens {
			lower := strings.ToLower(tok)
			if _, banned := forbiddenKeywords[lower]; banned {
				return "", false, fmt.Errorf("%w: forbidden keyword %q", ErrCommandBlocked, tok)
			}
		}
		if idx == 0 {
			mainTokens = tokens
		} else {
			pipeVerb := strings.ToLower(tokens[0])
			if _, ok := allowedPipeVerbs[pipeVerb]; !ok {
				return "", false, fmt.Errorf("%w: unsupported pipe filter %q", ErrCommandBlocked, tokens[0])
			}
			if len(tokens) < 2 {
				return "", false, fmt.Errorf("%w: pipe filter %q requires pattern", ErrCommandBlocked, tokens[0])
			}
		}
		normSegments = append(normSegments, strings.Join(tokens, " "))
	}

	hasPipe := len(normSegments) > 1
	cleanCmd := strings.Join(normSegments, " | ")
	verb := strings.ToLower(mainTokens[0])

	switch verb {
	case "display":
		if len(mainTokens) < 2 {
			return "", false, fmt.Errorf("%w: incomplete display command", ErrCommandBlocked)
		}
		if err := checkLargeTableGuard(mainTokens, hasPipe); err != nil {
			return "", false, err
		}
		return cleanCmd, false, nil

	case "ping", "tracert":
		if err := validateProbeCommand(verb, mainTokens[1:]); err != nil {
			return "", false, err
		}
		return cleanCmd, true, nil

	default:
		return "", false, fmt.Errorf("%w: unsupported command verb %q", ErrCommandBlocked, mainTokens[0])
	}
}

// checkLargeTableGuard 拦截无前缀/无过滤管道的 BGP / IPv6 / IP 全量路由表拉取，防止拖垮路由器 CPU。
func checkLargeTableGuard(tokens []string, hasPipe bool) error {
	if hasPipe {
		return nil
	}
	lower := make([]string, len(tokens))
	for i, t := range tokens {
		lower[i] = strings.ToLower(t)
	}

	// display bgp [...address-family...] routing-table （尾部为 routing-table 且无具体前缀或过滤）
	if len(lower) >= 3 && lower[1] == "bgp" && lower[len(lower)-1] == "routing-table" {
		return fmt.Errorf("%w: unfiltered full BGP routing-table query is forbidden; specify prefix or '| include'", ErrCommandBlocked)
	}

	// display ipv6 routing-table [vpn-instance <name>] （无前缀/statistics/过滤）
	if len(lower) >= 3 && (lower[1] == "ipv6" || lower[1] == "ip") && lower[2] == "routing-table" {
		if len(lower) == 3 {
			return fmt.Errorf("%w: unfiltered full %s routing-table query is forbidden; specify prefix, statistics or '| include'", ErrCommandBlocked, lower[1])
		}
		if len(lower) == 5 && lower[3] == "vpn-instance" {
			return fmt.Errorf("%w: unfiltered full vpn-instance routing-table query is forbidden; specify prefix or '| include'", ErrCommandBlocked)
		}
	}

	return nil
}

// validateProbeCommand 校验 ping / tracert 发包上限（-c <= 5, -s <= 1500）及探测目标存在性。
func validateProbeCommand(verb string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: %s requires target address", ErrCommandBlocked, verb)
	}

	flagsWithValue := map[string]bool{
		"-a":            true,
		"-c":            true,
		"-s":            true,
		"-m":            true,
		"-t":            true,
		"-h":            true,
		"-f":            false,
		"-q":            false,
		"-v":            false,
		"-r":            false,
		"-vpn-instance": true,
		"-si":           true,
		"-i":            true,
		"-p":            true,
		"-tos":          true,
	}

	targetCount := 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		lower := strings.ToLower(arg)

		if lower == "ipv6" || lower == "-ipv6" {
			continue
		}
		if strings.HasPrefix(lower, "-") {
			needsVal, allowed := flagsWithValue[lower]
			if !allowed {
				return fmt.Errorf("%w: unsupported %s option %q", ErrCommandBlocked, verb, arg)
			}
			if needsVal {
				if i+1 >= len(args) {
					return fmt.Errorf("%w: %s option %q requires value", ErrCommandBlocked, verb, arg)
				}
				val := args[i+1]
				i++
				switch lower {
				case "-c":
					n, err := strconv.Atoi(val)
					if err != nil || n < 1 || n > 5 {
						return fmt.Errorf("%w: %s -c count must be 1..5, got %q", ErrCommandBlocked, verb, val)
					}
				case "-s":
					n, err := strconv.Atoi(val)
					if err != nil || n < 1 || n > 1500 {
						return fmt.Errorf("%w: %s -s packet size must be 1..1500, got %q", ErrCommandBlocked, verb, val)
					}
				}
			}
			continue
		}
		targetCount++
	}

	if targetCount == 0 {
		return fmt.Errorf("%w: %s requires target host or IP", ErrCommandBlocked, verb)
	}
	return nil
}
