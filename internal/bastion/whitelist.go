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
// 大表保护与 ping/tracert 发包上限校验。
//
// 大表保护（Spec 02）针对 display ip/ipv6 routing-table 与 display bgp … routing-table 的全表查询：
// 既没有缩小范围的查询参数（前缀/IP、statistics、summary、peer、单个 vpn-instance 等），
// 也没有合法管道过滤时，在建连前拦截并返回 ErrCommandBlocked（400061）及缩小范围的提示。
// verbose、all 一类只放大输出的修饰词不算查询参数；掩码长度为 0 的查询目标后面只要还跟着别的关键字
// （如 display ip routing-table 0.0.0.0 0 longer-match）就覆盖整张表，同样按全表拦截。
// 带管道过滤算已缩小范围，但设备侧仍要遍历整张表，
// 输出由底层 256KB 读流上限、10s 超时与 8KB 头尾截断兜底。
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
		if idx == 0 {
			for _, tok := range tokens {
				lower := strings.ToLower(tok)
				if _, banned := forbiddenKeywords[lower]; banned {
					return "", false, fmt.Errorf("%w: forbidden keyword %q", ErrCommandBlocked, tok)
				}
			}
			mainTokens = tokens
		} else {
			// 管道后仅允许只读过滤动词（include/exclude/begin/section）；其后的搜索模式词不做写关键字误杀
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

	cleanCmd := strings.Join(normSegments, " | ")
	verb := strings.ToLower(mainTokens[0])

	switch verb {
	case "display":
		if len(mainTokens) < 2 {
			return "", false, fmt.Errorf("%w: incomplete display command", ErrCommandBlocked)
		}
		// 大表保护只看主命令段；带合法管道过滤的命令已在上面逐段校验，视为已缩小范围
		if len(segments) == 1 && isUnfilteredRoutingTableDump(lowerAll(mainTokens[1:])) {
			return "", false, fmt.Errorf("%w: unfiltered routing-table dump %q; %s", ErrCommandBlocked, cleanCmd, routingTableNarrowHint)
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
