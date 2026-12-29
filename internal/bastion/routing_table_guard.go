package bastion

import (
	"net/netip"
	"strings"
)

// routingTableKeyword 是大表保护识别的路由表关键字。华为 VRPv8 的关键字可以缩写，
// 所以一律按前缀匹配（rout、routing-t 都算），避免用缩写绕过。
const routingTableKeyword = "routing-table"

// routingTableNarrowHint 是拦截路由表全表时附带的缩小范围提示；其中给出的示例必须能通过白名单。
const routingTableNarrowHint = `narrow the scope with a lookup such as "display ip routing-table 10.1.0.0/24", ` +
	`statistics/summary/peer, or a pipe filter like "| include <pattern>"`

// scopeKeywords 是后面跟取值的范围关键字。取值为 all 时没有缩小范围（protocol all 等于全表），
// 取具体值（vpn-instance finance、route-distinguisher 1.2.3.4:5）才算查询参数。
var scopeKeywords = []string{"protocol", "vpn-instance", "instance", "route-distinguisher"}

// isUnfilteredRoutingTableDump 判断 display 主命令段是否为 Spec 02 点名的路由表全表查询，
// args 是去掉动词后的词元（已转小写）：
//   - display ip routing-table […] 与 display ipv6 routing-table […]
//   - display bgp <地址族…> routing-table […]，含 vpnv4/vpnv6/evpn 等以 routing-table 结尾的 BGP 全表
//
// verbose、all 一类只放大输出的修饰词不算查询参数；掩码长度为 0 的查询目标后面只要还跟着别的关键字
// （如 longer-match）就覆盖整张路由表，同样按全表处理。带合法管道过滤的命令由调用方视为已缩小范围，不在这里判断。
func isUnfilteredRoutingTableDump(args []string) bool {
	if len(args) < 2 {
		return false
	}
	switch {
	case isKeywordAbbrev(args[0], "ipv6"): // ip 是 ipv6 的前缀，一并覆盖
		if !isKeywordAbbrev(args[1], routingTableKeyword) {
			return false
		}
		return !hasNarrowingArgument(nil, args[2:])
	case isKeywordAbbrev(args[0], "bgp"):
		for k := 1; k < len(args); k++ {
			if isKeywordAbbrev(args[k], routingTableKeyword) {
				return !hasNarrowingArgument(args[1:k], args[k+1:])
			}
		}
	}
	return false
}

// hasNarrowingArgument 判断路由表命令里是否有缩小范围的查询参数。
// leading 是 BGP 的地址族限定词（display bgp 与 routing-table 之间）：它们本身不缩小范围，
// 只有带具体取值的 vpn-instance/instance/route-distinguisher 和 IP 字面量例外。
// trailing 是 routing-table 之后的词元：默认都是查询参数，只有只放大输出的修饰词例外。
func hasNarrowingArgument(leading, trailing []string) bool {
	for i := 0; i < len(leading); i++ {
		switch {
		case isIPLiteral(leading[i]):
			return true
		case isScopeKeyword(leading[i]):
			if i+1 >= len(leading) || !isAllScope(leading[i+1]) {
				return true
			}
			i++ // vpn-instance all、instance all：仍是全量
		}
	}
	return firstNarrowingIndex(trailing) >= 0
}

// firstNarrowingIndex 返回 trailing 里第一个缩小范围的查询参数下标，全是放大输出的修饰词时返回 -1。
func firstNarrowingIndex(trailing []string) int {
	for i := 0; i < len(trailing); i++ {
		if n := matchAllLookupTokens(trailing[i:]); n > 0 {
			i += n - 1 // 掩码为 0 且带其他关键字的查询覆盖整张表，不算查询参数
			continue
		}
		switch {
		case isKeywordAbbrev(trailing[i], "verbose"), isAllScope(trailing[i]):
			// verbose、all、all-routes：只放大输出
		case isScopeKeyword(trailing[i]) && i+1 < len(trailing) && isAllScope(trailing[i+1]):
			i++ // protocol all、vpn-instance all：取值为“全部”，没有缩小范围
		default:
			return i
		}
	}
	return -1
}

// matchAllLookupTokens 判断 trailing 开头是否为覆盖整张路由表的查询，是则返回 trailing 的长度（整段都不算查询参数），否则返回 0。
// 掩码长度为 0 的查询目标（0.0.0.0 0、::/0）后面只要还跟着别的关键字就匹配全部路由：
// 正常这个关键字是 longer-match，但它和 verbose 的先后、缩写因设备而异，不去辨认，一律按全表处理。
// 后面不带其他关键字的同一写法只精确查默认路由，仍然放行。
func matchAllLookupTokens(trailing []string) int {
	consumed, matchAll, ok := parseLookupPrefix(trailing)
	if !ok || !matchAll {
		return 0
	}
	// verbose 只放大输出，可能夹在查询目标和其他关键字之间（0.0.0.0 0 verbose longer-match）：跳过它
	for consumed < len(trailing) && isKeywordAbbrev(trailing[consumed], "verbose") {
		consumed++
	}
	if consumed >= len(trailing) {
		return 0
	}
	return len(trailing)
}

// parseLookupPrefix 解析 trailing 开头的查询目标（地址、地址加掩码或前缀），
// 返回它占的词元数、其掩码长度是否为 0、以及是否解析成功。
// 不带掩码的全零地址按多长掩码匹配未经真机验证，保守地按掩码 0 处理。
func parseLookupPrefix(trailing []string) (consumed int, matchAll bool, ok bool) {
	if len(trailing) == 0 {
		return 0, false, false
	}
	tok := trailing[0]
	if prefix, err := netip.ParsePrefix(tok); err == nil {
		return 1, prefix.Bits() == 0, true
	}
	addr, err := netip.ParseAddr(tok)
	if err != nil {
		// 只写掩码长度 0 的查询：同样覆盖全部地址
		return 1, isZeroMaskToken(tok), true
	}
	if len(trailing) > 1 && isMaskToken(trailing[1]) {
		return 2, isZeroMaskToken(trailing[1]), true
	}
	return 1, addr.Unmap().IsUnspecified(), true
}

// isMaskToken 判断 tok 是否为掩码（掩码长度或点分掩码）：只含数字和点。
// 带前导零的写法（024、0.0.0.00）解析库不认，设备可能认，所以不借用 IP 解析。
func isMaskToken(tok string) bool {
	return strings.Trim(tok, "0123456789.") == ""
}

// isZeroMaskToken 判断掩码 tok 的数值是否为 0，每一位都是 0 才算；调用方须先确认 tok 是掩码。
func isZeroMaskToken(tok string) bool {
	return strings.Trim(tok, "0.") == ""
}

// isKeywordAbbrev 判断 tok 是否为 keyword 的缩写（大小写已统一为小写的非空前缀）。
func isKeywordAbbrev(tok, keyword string) bool {
	return tok != "" && strings.HasPrefix(keyword, tok)
}

// isScopeKeyword 判断 tok 是否为范围关键字（protocol、vpn-instance、instance、route-distinguisher）或其缩写。
func isScopeKeyword(tok string) bool {
	for _, keyword := range scopeKeywords {
		if isKeywordAbbrev(tok, keyword) {
			return true
		}
	}
	return false
}

// isAllScope 判断 tok 是否表示“全部”：all 及其缩写，或 all-routes、all-vpn-instance 这类放大输出的词。
func isAllScope(tok string) bool {
	return strings.HasPrefix("all", tok) || strings.HasPrefix(tok, "all-")
}

// isIPLiteral 判断 tok 是否为 IP 地址或前缀字面量（10.1.0.0、10.1.0.0/24、2001:db8::/32）。
func isIPLiteral(tok string) bool {
	if _, err := netip.ParseAddr(tok); err == nil {
		return true
	}
	_, err := netip.ParsePrefix(tok)
	return err == nil
}

// lowerAll 返回全部转为小写的新词元切片，不修改入参。
func lowerAll(tokens []string) []string {
	out := make([]string, len(tokens))
	for i, tok := range tokens {
		out[i] = strings.ToLower(tok)
	}
	return out
}
