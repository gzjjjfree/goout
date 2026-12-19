// util/port_test.go
package util

import "testing"

// TestParsePortToInt 覆盖各输入形态：正数原样返回；负数/零/非法值归 0；
// 字符串去空白后取首个 "-" / "," 前的段（范围与逗号分隔语义）。
func TestParsePortToInt(t *testing.T) {
	tests := []struct {
		name string
		in   interface{}
		want int
	}{
		{"float64 positive", float64(10808), 10808},
		{"float64 zero", float64(0), 0},
		{"float64 negative", float64(-1), 0},
		{"int positive", 10809, 10809},
		{"int zero", 0, 0},
		{"int negative", -5, 0},
		{"string plain", "10808", 10808},
		{"string with spaces", "  10909  ", 10909},
		{"string range dash", "10808-10900", 10808},
		{"string comma list", "10808,10900", 10808},
		{"string negative", "-1", 0},
		{"string leading dash range", "-10808-10900", 0},
		{"string non numeric", "abc", 0},
		{"string empty", "", 0},
		{"nil", nil, 0},
		{"bool unsupported", true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParsePortToInt(tt.in); got != tt.want {
				t.Errorf("ParsePortToInt(%v) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}
