// ui/settings_inbounds_test.go
package ui

import "testing"

// TestNextInboundTagNumeric 验证入站序号按数值而非字典序递增。
// 回归点：字符串比较下 "in-10" < "in-9"（'1'<'9'），旧实现会让第 10 个
// 入站拿到与既有条目重复的 tag "in-9"；数值修复后应得 "in-10"。
func TestNextInboundTagNumeric(t *testing.T) {
	mk := func(tags ...string) *inboundsBuilder {
		b := &inboundsBuilder{cfg: &V2RayConfig{}}
		for _, tag := range tags {
			b.cfg.Inbounds = append(b.cfg.Inbounds, &Inbound{Tag: tag})
		}
		return b
	}

	tests := []struct {
		name    string
		tags    []string
		listLen int
		want    string
	}{
		{"empty falls back to list length", nil, 0, "in-0"},
		{"fallback counts entries", []string{"all", "gz"}, 2, "in-2"},
		{"contiguous in-1..in-9 yields in-10", []string{"in-1", "in-2", "in-3", "in-4", "in-5", "in-6", "in-7", "in-8", "in-9"}, 9, "in-10"},
		{"gap tags take max plus one", []string{"in-5", "in-12"}, 2, "in-13"},
		{"non in- tags ignored", []string{"all", "gz", "in-3"}, 3, "in-4"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := mk(tt.tags...)
			if got := b.nextInboundTag(tt.listLen); got != tt.want {
				t.Errorf("nextInboundTag(%d) with tags %v = %q, want %q", tt.listLen, tt.tags, got, tt.want)
			}
		})
	}

	// nil 条目不得 panic，且不影响序号计算。
	b := &inboundsBuilder{cfg: &V2RayConfig{Inbounds: []*Inbound{nil, {Tag: "in-7"}}}}
	if got := b.nextInboundTag(2); got != "in-8" {
		t.Errorf("nextInboundTag with nil entry = %q, want %q", got, "in-8")
	}
}

// TestNextInboundPort 验证端口从已用最大值 +1 分配，且计入 tag=all 的固定端口。
func TestNextInboundPort(t *testing.T) {
	b := &inboundsBuilder{cfg: &V2RayConfig{Inbounds: []*Inbound{
		{Tag: "all", Port: allInboundPort},
		{Tag: "in-1", Port: 10808},
	}}}
	if got := b.nextInboundPort(); got != allInboundPort+1 {
		t.Errorf("nextInboundPort() = %d, want %d", got, allInboundPort+1)
	}

	empty := &inboundsBuilder{cfg: &V2RayConfig{}}
	if got := empty.nextInboundPort(); got != 1 {
		t.Errorf("nextInboundPort on empty = %d, want 1", got)
	}
}
