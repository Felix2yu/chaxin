package textutil

import "testing"

func TestTruncateRunes(t *testing.T) {
	s := "中文abc"
	if got, cut := TruncateRunes(s, 10); got != s || cut {
		t.Fatalf("短文本不应截断: %q %v", got, cut)
	}
	if got, cut := TruncateRunes(s, 3); got != "中文a" || !cut {
		t.Fatalf("按字符截断错误: %q %v", got, cut)
	}
	if got, cut := TruncateRunes("", 0); got != "" || cut {
		t.Fatalf("空文本不应标记截断: %q %v", got, cut)
	}
}

func TestTruncateRunesAtLine(t *testing.T) {
	// 换行位于后半段时应切在换行处
	s := "abcdef\nghijkl"
	got, cut := TruncateRunesAtLine(s, 10)
	if !cut || got != "abcdef" {
		t.Fatalf("应切在换行处: %q %v", got, cut)
	}
	// 换行位于前半段时不做换行切分
	s2 := "ab\ncdefghijklmn"
	got, cut = TruncateRunesAtLine(s2, 8)
	if !cut || got != "ab\ncdefg" {
		t.Fatalf("不应切在前半段换行处: %q %v", got, cut)
	}
}

func TestTruncateBytes(t *testing.T) {
	s := "中文abc"
	got, cut := TruncateBytes(s, 4)
	if !cut || got != "中" {
		t.Fatalf("应按 UTF-8 边界截断: %q %v", got, cut)
	}
	if got, cut := TruncateBytes("abc", 10); got != "abc" || cut {
		t.Fatalf("未超限不应截断: %q %v", got, cut)
	}
}
