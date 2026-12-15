package bastion

import (
	"errors"
	"testing"
)

func TestValidateHuaweiReadonlyCommand_AllowAndBlock(t *testing.T) {
	allowed := []struct {
		name      string
		cmd       string
		wantClean string
		wantProbe bool
	}{
		{"display_iface_brief", "display interface brief", "display interface brief", false},
		{"display_optical_pipe", "  display   optical-module brief | include  Eth ", "display optical-module brief | include Eth", false},
		{"display_bfd", "display bfd session all verbose", "display bfd session all verbose", false},
		{"display_srv6", "display srv6-te policy verbose", "display srv6-te policy verbose", false},
		{"display_isis_peer", "display isis peer | exclude Down", "display isis peer | exclude Down", false},
		{"display_bgp_full", "display bgp routing-table", "display bgp routing-table", false},
		{"display_bgp_vpnv4_full", "display bgp vpnv4 all routing-table", "display bgp vpnv4 all routing-table", false},
		{"display_bgp_with_prefix", "display bgp routing-table 10.1.0.0/24", "display bgp routing-table 10.1.0.0/24", false},
		{"display_bgp_with_pipe", "display bgp routing-table | include 10.1.1.1", "display bgp routing-table | include 10.1.1.1", false},
		{"display_ipv6_full", "display ipv6 routing-table", "display ipv6 routing-table", false},
		{"display_ipv6_with_prefix", "display ipv6 routing-table 2001:db8::/32", "display ipv6 routing-table 2001:db8::/32", false},
		{"display_ip_full", "display ip routing-table", "display ip routing-table", false},
		{"display_ip_stats", "display ip routing-table statistics", "display ip routing-table statistics", false},
		{"display_startup", "display startup", "display startup", false},
		{"display_patch", "display patch-information", "display patch-information", false},
		{"display_pipe_sysname", "display current-configuration | include sysname", "display current-configuration | include sysname", false},
		{"display_pipe_shutdown", "display interface | include shutdown", "display interface | include shutdown", false},
		{"display_pipe_undo", "display current-configuration | exclude undo", "display current-configuration | exclude undo", false},
		{"display_multi_pipe", "display current-configuration interface GE1/0/1 | begin interface | section ip", "display current-configuration interface GE1/0/1 | begin interface | section ip", false},
		{"ping_safe_default", "ping 10.0.0.1", "ping 10.0.0.1", true},
		{"ping_safe_bounds", "ping -c 5 -s 1500 -vpn-instance finance 10.0.0.1", "ping -c 5 -s 1500 -vpn-instance finance 10.0.0.1", true},
		{"ping_ipv6", "ping ipv6 -c 3 2001:db8::1", "ping ipv6 -c 3 2001:db8::1", true},
		{"tracert_safe", "tracert -a 10.0.0.2 10.0.0.1", "tracert -a 10.0.0.2 10.0.0.1", true},
	}

	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			clean, isProbe, err := ValidateHuaweiReadonlyCommand(tc.cmd)
			if err != nil {
				t.Fatalf("ValidateHuaweiReadonlyCommand(%q) unexpected error = %v", tc.cmd, err)
			}
			if clean != tc.wantClean {
				t.Errorf("clean = %q, want %q", clean, tc.wantClean)
			}
			if isProbe != tc.wantProbe {
				t.Errorf("isProbe = %v, want %v", isProbe, tc.wantProbe)
			}
		})
	}

	blocked := []struct {
		name string
		cmd  string
	}{
		{"empty", ""},
		{"whitespace_only", "   \t  "},
		{"newline_injection", "display version\nreboot"},
		{"cr_injection", "display version\rsystem-view"},
		{"semicolon_injection", "display version; undo interface GE1/0/1"},
		{"and_injection", "display version && reboot"},
		{"or_injection", "display version || reboot"},
		{"redirect_injection", "display version > flash:/a.txt"},
		{"system_view", "system-view"},
		{"system_view_case", "System-View"},
		{"sys_short", "sys"},
		{"undo_cmd", "undo interface GE1/0/1"},
		{"reset_cmd", "reset bgp all"},
		{"reboot_cmd", "reboot fast"},
		{"save_cmd", "save"},
		{"commit_cmd", "commit"},
		{"delete_cmd", "delete flash:/vrpcfg.zip"},
		{"format_cmd", "format flash:"},
		{"sysname_cmd", "sysname R2"},
		{"startup_cmd", "startup saved-configuration vrpcfg.zip"},
		{"debugging_cmd", "debugging bgp packet"},
		{"stelnet_cmd", "stelnet 10.0.0.2"},
		{"illegal_pipe_verb", "display version | tee /tmp/x"},
		{"illegal_pipe_save", "display version | save"},
		{"empty_pipe_segment", "display version | "},
		{"pipe_missing_pattern", "display version | include"},
		{"incomplete_display", "display"},
		{"ping_count_too_high", "ping -c 6 10.0.0.1"},
		{"ping_count_zero", "ping -c 0 10.0.0.1"},
		{"ping_count_nan", "ping -c abc 10.0.0.1"},
		{"ping_size_too_high", "ping -s 1501 10.0.0.1"},
		{"ping_missing_target", "ping -c 3"},
		{"ping_unknown_flag", "ping -evil 10.0.0.1"},
		{"tracert_missing_target", "tracert"},
	}

	for _, tc := range blocked {
		t.Run("block_"+tc.name, func(t *testing.T) {
			_, _, err := ValidateHuaweiReadonlyCommand(tc.cmd)
			if !errors.Is(err, ErrCommandBlocked) {
				t.Errorf("ValidateHuaweiReadonlyCommand(%q) error = %v, want ErrCommandBlocked", tc.cmd, err)
			}
		})
	}
}
