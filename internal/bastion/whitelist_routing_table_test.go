package bastion

import (
	"errors"
	"strings"
	"testing"
)

// TestValidateHuaweiReadonlyCommand_RoutingTableFullDumpBlocked 覆盖 Spec 02 的大表保护（审计项 02-1）：
// Spec 点名的三类路由表全表（display ip/ipv6 routing-table、display bgp … routing-table）在既没有
// 查询参数、也没有管道过滤时被拦截。只放大输出的修饰词不算查询参数；关键字按前缀匹配，
// 所以缩写、大小写与多余空白都绕不过。
func TestValidateHuaweiReadonlyCommand_RoutingTableFullDumpBlocked(t *testing.T) {
	blocked := []struct {
		name string
		cmd  string
	}{
		// Spec 点名的路由表全表
		{"ip_full_table", "display ip routing-table"},
		{"ipv6_full_table", "display ipv6 routing-table"},
		{"bgp_full_table", "display bgp routing-table"},
		{"bgp_vpnv4_all", "display bgp vpnv4 all routing-table"},
		{"bgp_vpnv6_all", "display bgp vpnv6 all routing-table"},
		{"bgp_ipv6_unicast", "display bgp ipv6 unicast routing-table"},
		{"bgp_evpn_all", "display bgp evpn all routing-table"},
		{"bgp_l2vpn_evpn_all", "display bgp l2vpn evpn all routing-table"},
		{"bgp_other_family_full_table", "display bgp multicast routing-table"},
		// 只放大输出、不缩小范围的修饰词不算查询参数
		{"ip_verbose", "display ip routing-table verbose"},
		{"ip_all_routes", "display ip routing-table all-routes"},
		{"ip_all_routes_verbose", "display ip routing-table all-routes verbose"},
		{"ip_all_vpn_instance", "display ip routing-table all-vpn-instance"},
		{"ip_protocol_all", "display ip routing-table protocol all"},
		{"ip_protocol_all_verbose", "display ip routing-table protocol all verbose"},
		{"ip_vpn_instance_all", "display ip routing-table vpn-instance all"},
		{"ipv6_verbose", "display ipv6 routing-table verbose"},
		{"bgp_verbose", "display bgp routing-table verbose"},
		{"bgp_vpnv4_vpn_instance_all", "display bgp vpnv4 vpn-instance all routing-table"},
		{"bgp_evpn_instance_all", "display bgp evpn instance all routing-table"},
		// 零长度前缀的 longer-match 查询匹配全部路由，等于全表
		{"ip_zero_mask_longer_match", "display ip routing-table 0.0.0.0 0 longer-match"},
		{"ip_zero_mask_dotted_longer_match", "display ip routing-table 0.0.0.0 0.0.0.0 longer-match"},
		{"ip_zero_prefix_longer_match", "display ip routing-table 0.0.0.0/0 longer-match"},
		{"ip_any_address_zero_mask_longer_match", "display ip routing-table 10.1.0.0 0 longer-match"},
		{"ip_any_zero_prefix_longer_match", "display ip routing-table 10.1.0.0/0 longer-match"},
		{"ip_zero_mask_longer_match_verbose", "display ip routing-table 0.0.0.0 0 longer-match verbose"},
		// 全零地址不带掩码时 longer-match 的匹配范围未经真机验证，按保守处理
		{"ip_unspecified_longer_match", "display ip routing-table 0.0.0.0 longer-match"},
		{"ip_mask_length_zero_longer_match", "display ip routing-table 0 longer-match"},
		{"ipv6_zero_mask_longer_match", "display ipv6 routing-table :: 0 longer-match"},
		{"ipv6_zero_prefix_longer_match", "display ipv6 routing-table ::/0 longer-match"},
		{"ipv6_unspecified_longer_match", "display ipv6 routing-table :: longer-match"},
		{"ipv6_mapped_unspecified_longer_match", "display ipv6 routing-table ::ffff:0.0.0.0 longer-match"},
		{"ipv6_zero_mask_longer_match_verbose", "display ipv6 routing-table :: 0 longer-match verbose"},
		{"bgp_zero_mask_longer_match", "display bgp routing-table 0.0.0.0 0 longer-match"},
		{"bgp_vpnv4_all_zero_mask_longer_match", "display bgp vpnv4 all routing-table 0.0.0.0 0 longer-match"},
		{"zero_mask_longer_match_mixed_case", "Display IP Routing-Table 0.0.0.0 0 Longer-Match"},
		// 关键字顺序（verbose 夹在中间）和带前导零的掩码同样未经真机验证：可能是零掩码的 longer-match 一律按全表拦截
		{"ip_zero_mask_verbose_before_longer_match", "display ip routing-table 0.0.0.0 0 verbose longer-match"},
		{"ip_zero_mask_abbrev_verbose_before_longer_match", "display ip routing-table 0.0.0.0 0 ver longer"},
		{"ip_zero_prefix_verbose_before_longer_match", "display ip routing-table 0.0.0.0/0 verbose longer-match"},
		{"ipv6_zero_mask_verbose_before_longer_match", "display ipv6 routing-table :: 0 verbose longer-match"},
		{"bgp_zero_mask_verbose_before_longer_match", "display bgp routing-table 0.0.0.0 0 verbose longer-match"},
		{"ip_zero_mask_leading_zero_length_longer_match", "display ip routing-table 0.0.0.0 00 longer-match"},
		{"ip_zero_mask_leading_zero_mask_longer_match", "display ip routing-table 0.0.0.0 0.0.0.00 longer-match"},
		{"ip_mask_length_leading_zero_longer_match", "display ip routing-table 00 longer-match"},
		// 零掩码的查询目标后面只要还跟着别的关键字就按全表拦截，不去辨认这个关键字是什么
		{"ip_zero_mask_then_other_keyword", "display ip routing-table 0.0.0.0 0 statistics"},
		{"ip_zero_mask_longer_match_then_extra_token", "display ip routing-table 0.0.0.0 0 longer-match 24"},
		// 关键字按前缀匹配：缩写不能绕过
		{"abbrev_ip_r", "display ip r"},
		{"abbrev_ip_rout", "display ip rout"},
		{"abbrev_ip_routing_t", "display ip routing-t"},
		{"abbrev_ip_verbose", "display ip routing-table ver"},
		{"abbrev_ip_all_routes", "display ip routing-table all-r"},
		{"abbrev_ip_protocol_all", "display ip routing-table proto all"},
		{"abbrev_ip_family", "display i routing-table"},
		{"abbrev_ipv6_rou", "display ipv6 rou"},
		{"abbrev_bgp_rou", "display bgp vpnv4 all rout"},
		{"abbrev_bgp_ipv6_unicast", "display bgp ipv6 uni rout"},
		{"abbrev_bgp_all", "display bgp vpnv4 al routing-table"},
		{"abbrev_bgp_vpn_instance_all", "display bgp vpnv4 vpn-inst all routing-table"},
		{"abbrev_ip_zero_mask_longer", "display ip rout 0.0.0.0 0 longer"},
		{"abbrev_ip_zero_mask_l", "display ip routing-table 0.0.0.0 0 l"},
		{"abbrev_ipv6_zero_mask_longer", "display ipv6 routing-table ::/0 lon"},
		{"route_distinguisher_all", "display bgp vpnv4 route-distinguisher all routing-table"},
		{"abbrev_verb_is_not_display", "disp bgp routing-table"},
		// 大小写与空白不影响判定
		{"upper_case", "Display IP Routing-Table"},
		{"mixed_case_verbose", "display ip routing-table VERBOSE"},
		{"extra_spaces", "display   ip    routing-table"},
		{"tab_separated", "display\tip\trouting-table"},
		{"outer_whitespace", "  display ip routing-table  "},
		{"abbrev_with_case_and_spaces", "  Display  IP  Rout  "},
	}

	for _, tc := range blocked {
		t.Run(tc.name, func(t *testing.T) {
			clean, isProbe, err := ValidateHuaweiReadonlyCommand(tc.cmd)
			if !errors.Is(err, ErrCommandBlocked) {
				t.Fatalf("ValidateHuaweiReadonlyCommand(%q) = (%q, %v, %v), want ErrCommandBlocked", tc.cmd, clean, isProbe, err)
			}
			if clean != "" || isProbe {
				t.Errorf("ValidateHuaweiReadonlyCommand(%q) = (%q, %v), want empty command and isProbe=false", tc.cmd, clean, isProbe)
			}
		})
	}
}

// TestValidateHuaweiReadonlyCommand_RoutingTableFilteredAllowed 覆盖大表保护的放行一侧：
// 带缩小范围的查询参数（前缀/IP、statistics、summary、peer、单个 vpn-instance）或带合法管道过滤的路由表命令照常放行。
func TestValidateHuaweiReadonlyCommand_RoutingTableFilteredAllowed(t *testing.T) {
	allowed := []struct{ name, cmd, wantClean string }{
		{"ip_prefix_cidr", "display ip routing-table 10.1.0.0/24", "display ip routing-table 10.1.0.0/24"},
		{"ip_address", "display ip routing-table 10.1.0.0", "display ip routing-table 10.1.0.0"},
		{"ip_address_mask_length", "display ip routing-table 10.1.0.0 24", "display ip routing-table 10.1.0.0 24"},
		{"ip_address_mask_verbose", "display ip routing-table 10.1.0.0 255.255.255.0 verbose", "display ip routing-table 10.1.0.0 255.255.255.0 verbose"},
		{"ip_longer_match", "display ip routing-table 10.1.0.0 longer-match", "display ip routing-table 10.1.0.0 longer-match"},
		// 全零地址不带 longer-match：只查默认路由，输出有限
		{"ip_default_route", "display ip routing-table 0.0.0.0", "display ip routing-table 0.0.0.0"},
		{"ip_default_route_zero_mask", "display ip routing-table 0.0.0.0 0", "display ip routing-table 0.0.0.0 0"},
		{"ip_default_route_zero_prefix", "display ip routing-table 0.0.0.0/0", "display ip routing-table 0.0.0.0/0"},
		{"ip_default_route_dotted_zero_mask", "display ip routing-table 0.0.0.0 0.0.0.0", "display ip routing-table 0.0.0.0 0.0.0.0"},
		{"ip_mask_length_zero", "display ip routing-table 0", "display ip routing-table 0"},
		{"ip_default_route_verbose", "display ip routing-table 0.0.0.0 verbose", "display ip routing-table 0.0.0.0 verbose"},
		{"ipv6_default_route_zero_mask", "display ipv6 routing-table :: 0", "display ipv6 routing-table :: 0"},
		// 掩码不为 0 的 longer-match 只看该前缀之内，照常算查询参数
		{"ip_mask_length_longer_match", "display ip routing-table 10.1.0.0 24 longer-match", "display ip routing-table 10.1.0.0 24 longer-match"},
		{"ip_dotted_mask_longer_match", "display ip routing-table 10.1.0.0 255.255.255.0 longer-match", "display ip routing-table 10.1.0.0 255.255.255.0 longer-match"},
		{"ip_prefix_longer_match", "display ip routing-table 10.1.0.0/24 longer-match", "display ip routing-table 10.1.0.0/24 longer-match"},
		{"ip_zero_address_mask8_longer_match", "display ip routing-table 0.0.0.0 8 longer-match", "display ip routing-table 0.0.0.0 8 longer-match"},
		{"ip_nonzero_mask_dotted_longer_match", "display ip routing-table 0.0.0.0 255.0.0.0 longer-match", "display ip routing-table 0.0.0.0 255.0.0.0 longer-match"},
		// 掩码按数值比较：带前导零的非零掩码不会被误当成零掩码
		{"ip_mask_length_leading_zero_longer_match", "display ip routing-table 10.1.0.0 024 longer-match", "display ip routing-table 10.1.0.0 024 longer-match"},
		{"ip_default_route_zero_mask_verbose", "display ip routing-table 0.0.0.0 0 verbose", "display ip routing-table 0.0.0.0 0 verbose"},
		// verbose 可以缩写，缩写的 verbose 同样不算“别的关键字”
		{"ip_default_route_zero_mask_abbrev_verbose", "display ip routing-table 0.0.0.0 0 ver", "display ip routing-table 0.0.0.0 0 ver"},
		{"ip_default_route_abbrev_verbose", "display ip routing-table 0.0.0.0 v", "display ip routing-table 0.0.0.0 v"},
		{"ipv6_default_route_verbose", "display ipv6 routing-table :: verbose", "display ipv6 routing-table :: verbose"},
		// 全零地址配非零掩码是普通查询：掩码要算进查询目标，不能因为地址是 0.0.0.0 就当成零掩码
		{"ip_zero_address_mask8", "display ip routing-table 0.0.0.0 8", "display ip routing-table 0.0.0.0 8"},
		{"ipv6_zero_address_mask64", "display ipv6 routing-table :: 64", "display ipv6 routing-table :: 64"},
		{"ipv6_mask_length_longer_match", "display ipv6 routing-table 2001:db8:: 64 longer-match", "display ipv6 routing-table 2001:db8:: 64 longer-match"},
		{"ipv6_zero_prefix_length64_longer_match", "display ipv6 routing-table ::/64 longer-match", "display ipv6 routing-table ::/64 longer-match"},
		{"ip_statistics", "display ip routing-table statistics", "display ip routing-table statistics"},
		{"ip_statistics_all", "display ip routing-table statistics all", "display ip routing-table statistics all"},
		{"ip_summary", "display ip routing-table summary", "display ip routing-table summary"},
		{"ip_protocol_bgp", "display ip routing-table protocol bgp", "display ip routing-table protocol bgp"},
		{"ip_protocol_bgp_verbose", "display ip routing-table protocol bgp verbose", "display ip routing-table protocol bgp verbose"},
		{"ip_vpn_instance", "display ip routing-table vpn-instance finance", "display ip routing-table vpn-instance finance"},
		{"ip_vpn_instance_verbose", "display ip routing-table vpn-instance finance verbose", "display ip routing-table vpn-instance finance verbose"},
		{"ip_ip_prefix_name", "display ip routing-table ip-prefix cust-a", "display ip routing-table ip-prefix cust-a"},
		{"ipv6_address_mask_length", "display ipv6 routing-table 2001:db8:: 64", "display ipv6 routing-table 2001:db8:: 64"},
		{"ipv6_statistics", "display ipv6 routing-table statistics", "display ipv6 routing-table statistics"},
		{"ipv6_vpn_instance", "display ipv6 routing-table vpn-instance finance", "display ipv6 routing-table vpn-instance finance"},
		{"bgp_prefix", "display bgp routing-table 10.1.0.0/24", "display bgp routing-table 10.1.0.0/24"},
		{"bgp_peer", "display bgp routing-table peer 10.1.1.1", "display bgp routing-table peer 10.1.1.1"},
		{"bgp_peer_advertised", "display bgp routing-table peer 10.1.1.1 advertised-routes", "display bgp routing-table peer 10.1.1.1 advertised-routes"},
		{"bgp_statistics", "display bgp routing-table statistics", "display bgp routing-table statistics"},
		{"bgp_summary", "display bgp routing-table summary", "display bgp routing-table summary"},
		{"bgp_vpnv4_all_statistics", "display bgp vpnv4 all routing-table statistics", "display bgp vpnv4 all routing-table statistics"},
		{"bgp_vpnv4_all_peer", "display bgp vpnv4 all routing-table peer 10.1.1.1", "display bgp vpnv4 all routing-table peer 10.1.1.1"},
		{"bgp_vpnv4_vpn_instance", "display bgp vpnv4 vpn-instance cust-a routing-table", "display bgp vpnv4 vpn-instance cust-a routing-table"},
		{"bgp_vpnv4_vpn_instance_statistics", "display bgp vpnv4 vpn-instance cust-a routing-table statistics", "display bgp vpnv4 vpn-instance cust-a routing-table statistics"},
		// 已经限定到一个 VPN 实例：实例内的 longer-match 查询只看这一张表，照常放行
		{"bgp_vpnv4_vpn_instance_zero_mask_longer_match", "display bgp vpnv4 vpn-instance cust-a routing-table 0.0.0.0 0 longer-match", "display bgp vpnv4 vpn-instance cust-a routing-table 0.0.0.0 0 longer-match"},
		{"bgp_evpn_instance", "display bgp evpn instance evpn-a routing-table", "display bgp evpn instance evpn-a routing-table"},
		{"bgp_evpn_instance_prefix", "display bgp evpn instance evpn-a routing-table prefix p1", "display bgp evpn instance evpn-a routing-table prefix p1"},
		// 按 RD 查一个 VPN 的 BGP 表，与 vpn-instance 一样算缩小范围
		{"bgp_vpnv4_route_distinguisher", "display bgp vpnv4 route-distinguisher 1.2.3.4:5 routing-table", "display bgp vpnv4 route-distinguisher 1.2.3.4:5 routing-table"},
		{"bgp_vpnv4_route_distinguisher_asn", "display bgp vpnv4 route-distinguisher 100:100 routing-table", "display bgp vpnv4 route-distinguisher 100:100 routing-table"},
		{"bgp_vpnv6_route_distinguisher", "display bgp vpnv6 route-distinguisher 65000:100 routing-table", "display bgp vpnv6 route-distinguisher 65000:100 routing-table"},
		{"bgp_evpn_route_distinguisher_prefix", "display bgp evpn route-distinguisher 1.2.3.4:5 routing-table 10.1.0.0/24", "display bgp evpn route-distinguisher 1.2.3.4:5 routing-table 10.1.0.0/24"},
		{"bgp_route_distinguisher_without_value", "display bgp vpnv4 route-distinguisher routing-table", "display bgp vpnv4 route-distinguisher routing-table"},
		{"bgp_ipv6_unicast_prefix", "display bgp ipv6 unicast routing-table 2001:db8::/32", "display bgp ipv6 unicast routing-table 2001:db8::/32"},
		// IP 字面量出现在关键字之前，同样是查询目标
		{"bgp_ip_before_keyword", "display bgp peer 10.2.2.2 routing-table", "display bgp peer 10.2.2.2 routing-table"},
		// 以 a 开头的查询参数（EVPN 路由类型、AS 路径过滤器名）是缩小范围，不能被当成 all 一类修饰词
		{"bgp_evpn_ad_route", "display bgp evpn all routing-table ad-route", "display bgp evpn all routing-table ad-route"},
		{"bgp_as_path_filter_named_all", "display bgp routing-table as-path-filter as-all", "display bgp routing-table as-path-filter as-all"},
		// 范围关键字后面没有取值：设备侧会报错或查不到实例，不是全表
		{"bgp_scope_keyword_without_value", "display bgp vpnv4 vpn-instance routing-table", "display bgp vpnv4 vpn-instance routing-table"},
		// 只写了地址族的不完整命令交由设备报错，不算全表
		{"incomplete_family_ip", "display ip", "display ip"},
		{"incomplete_family_ipv6", "display ipv6", "display ipv6"},
		{"incomplete_family_bgp", "display bgp", "display bgp"},
		// 缩写与大小写：带查询参数照样放行，规范化只压空白、不改大小写
		{"abbrev_ip_prefix", "display ip rout 10.1.0.0/24", "display ip rout 10.1.0.0/24"},
		{"abbrev_bgp_route_distinguisher", "display bgp vpnv4 route-d 1.2.3.4:5 routing-table", "display bgp vpnv4 route-d 1.2.3.4:5 routing-table"},
		{"mixed_case_statistics", "  Display  IP  Routing-Table  Statistics ", "Display IP Routing-Table Statistics"},
		// 只带合法管道过滤也算过滤
		{"ip_pipe_include", `display ip routing-table | include 10\.1\.`, `display ip routing-table | include 10\.1\.`},
		{"ip_pipe_begin", "display ip routing-table | begin ^Flags", "display ip routing-table | begin ^Flags"},
		{"ipv6_pipe_exclude", "display ipv6 routing-table | exclude ::/0", "display ipv6 routing-table | exclude ::/0"},
		{"bgp_pipe_exclude", "display bgp routing-table | exclude Idle", "display bgp routing-table | exclude Idle"},
		{"bgp_vpnv4_pipe_section", `display bgp vpnv4 all routing-table | section 10\.1\.`, `display bgp vpnv4 all routing-table | section 10\.1\.`},
		{"bgp_verbose_pipe_include", `display bgp routing-table verbose | include 10\.1\.`, `display bgp routing-table verbose | include 10\.1\.`},
	}

	for _, tc := range allowed {
		t.Run(tc.name, func(t *testing.T) {
			clean, isProbe, err := ValidateHuaweiReadonlyCommand(tc.cmd)
			if err != nil {
				t.Fatalf("ValidateHuaweiReadonlyCommand(%q) unexpected error = %v", tc.cmd, err)
			}
			if clean != tc.wantClean {
				t.Errorf("clean = %q, want %q", clean, tc.wantClean)
			}
			if isProbe {
				t.Errorf("isProbe = true, want false")
			}
		})
	}
}

// TestValidateHuaweiReadonlyCommand_RoutingTableBlockCarriesHint 覆盖拦截提示：
// 错误信息要告诉调用方怎么缩小范围，提示里给出的写法本身必须能通过白名单。
func TestValidateHuaweiReadonlyCommand_RoutingTableBlockCarriesHint(t *testing.T) {
	_, _, err := ValidateHuaweiReadonlyCommand("display bgp vpnv4 all routing-table")
	if !errors.Is(err, ErrCommandBlocked) {
		t.Fatalf("ValidateHuaweiReadonlyCommand() error = %v, want ErrCommandBlocked", err)
	}
	for _, want := range []string{"routing-table", "10.1.0.0/24", "| include"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}

	const example = "display ip routing-table 10.1.0.0/24"
	if !strings.Contains(err.Error(), example) {
		t.Fatalf("error %q does not contain the example %q", err, example)
	}
	clean, _, exampleErr := ValidateHuaweiReadonlyCommand(example)
	if exampleErr != nil || clean != example {
		t.Errorf("example %q in the hint must pass the whitelist, got (%q, %v)", example, clean, exampleErr)
	}
}

// TestValidateHuaweiReadonlyCommand_LargeTableScopePinned 钉住 02-1 的范围：大表保护只针对 Spec 02
// 点名的路由表全表，其他大表与不含路由表关键字的命令不在拦截范围内（扩不扩范围需要另行决策）。
func TestValidateHuaweiReadonlyCommand_LargeTableScopePinned(t *testing.T) {
	outOfScope := []struct{ name, cmd, wantClean string }{
		{"arp", "display arp", "display arp"},
		{"mac_address", "display mac-address", "display mac-address"},
		{"current_configuration", "display current-configuration", "display current-configuration"},
		{"interface_brief", "display interface brief", "display interface brief"},
		{"ip_interface_brief", "display ip interface brief", "display ip interface brief"},
		{"other_routing_family_multicast", "display multicast routing-table", "display multicast routing-table"},
		{"other_routing_family_ipv6_multicast", "display ipv6 multicast routing-table", "display ipv6 multicast routing-table"},
		{"similar_keyword_routing_policy", "display ip routing-policy cust-a", "display ip routing-policy cust-a"},
		{"bgp_without_keyword", "display bgp peer 10.1.1.1", "display bgp peer 10.1.1.1"},
		{"keyword_only_in_pipe", "display current-configuration | include routing-table", "display current-configuration | include routing-table"},
	}

	for _, tc := range outOfScope {
		t.Run(tc.name, func(t *testing.T) {
			clean, _, err := ValidateHuaweiReadonlyCommand(tc.cmd)
			if err != nil {
				t.Fatalf("ValidateHuaweiReadonlyCommand(%q) unexpected error = %v", tc.cmd, err)
			}
			if clean != tc.wantClean {
				t.Errorf("clean = %q, want %q", clean, tc.wantClean)
			}
		})
	}
}

// TestIsIPLiteral 钉住查询目标里 IP 字面量的识别：单个地址和带掩码的前缀都算，
// 实例名、all、非法前缀和地址加掩码长度两个词元都不算。
func TestIsIPLiteral(t *testing.T) {
	cases := map[string]bool{
		"10.1.0.0":    true,
		"10.1.0.0/24": true,
		"2001:db8::1": true,
		"fd00::/64":   true,
		"cust-a":      false,
		"all":         false,
		"10.1.0.0/33": false,
		"10.1.0.0 24": false,
		"":            false,
	}

	for tok, want := range cases {
		if got := isIPLiteral(tok); got != want {
			t.Errorf("isIPLiteral(%q) = %v, want %v", tok, got, want)
		}
	}
}
