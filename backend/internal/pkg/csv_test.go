package pkg

import "testing"

// F7：统计导出与审计导出此前各写一份引号转义，只有短链导出做了公式防护。
// 用户可控的标题 / User-Agent / IP 只要以 = + - @ 开头，就会被 Excel 当公式执行。
func TestCSVGuardPrefixNeutralisesFormulas(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"=cmd|'/c calc'!A0", "'=cmd|'/c calc'!A0"},
		{"+1+1", "'+1+1"},
		{"-2+3", "'-2+3"},
		{"@SUM(A1:A2)", "'@SUM(A1:A2)"},
		{"\tTAB", "'\tTAB"},
		{"\rCR", "'\rCR"},
		{"https://example.com/a", "https://example.com/a"},
		{"", ""},
		{"中文标题", "中文标题"},
	}
	for _, tc := range cases {
		if got := CSVGuardPrefix(tc.in); got != tc.want {
			t.Errorf("CSVGuardPrefix(%q) = %q, 期望 %q", tc.in, got, tc.want)
		}
	}
}

func TestCSVSafeCellAlsoEscapesQuotes(t *testing.T) {
	if got, want := CSVSafeCell(`=HYPERLINK("http://x","y")`), `'=HYPERLINK(""http://x"",""y"")`; got != want {
		t.Errorf("CSVSafeCell = %q, 期望 %q", got, want)
	}
	if got := CSVSafeCell(`a"b`); got != `a""b` {
		t.Errorf("普通引号应被转义，得到 %q", got)
	}
	// 前缀必须加在转义之后：先加前缀再转义会把 ' 也带进引号里。
	if got := CSVSafeCell("=a\"b"); got != `'=a""b` {
		t.Errorf("带引号的公式单元格 = %q", got)
	}
}
