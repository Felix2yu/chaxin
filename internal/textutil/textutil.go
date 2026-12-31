// Package textutil 提供不额外分配切片的大文本截断工具。
package textutil

import (
	"unicode/utf8"
)

// TruncateRunes 按字符（rune）截断文本，返回截断后的文本与是否发生截断。
// 通过字节扫描定位 UTF-8 边界，避免将整串转换为 []rune 造成的 4 倍内存放大。
func TruncateRunes(s string, max int) (string, bool) {
	if max <= 0 {
		if s == "" {
			return "", false
		}
		return "", true
	}
	// 字节数不小于字符数：字节长度未超限时必然不需要截断。
	if len(s) <= max {
		return s, false
	}
	i, count := 0, 0
	for i < len(s) && count < max {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		count++
	}
	if i >= len(s) {
		return s, false
	}
	return s[:i], true
}

// TruncateRunesAtLine 按字符截断文本；需要截断时优先切在末尾换行处
// （仅当换行位于后半段时），否则直接切在第 max 个字符。返回截断后的文本与是否截断。
func TruncateRunesAtLine(s string, max int) (string, bool) {
	prefix, truncated := TruncateRunes(s, max)
	if !truncated {
		return s, false
	}
	// 从截断后的末尾向前扫描换行，保持与原 []rune 实现相同的切分语义。
	i := len(prefix)
	runeIdx := max - 1
	for runeIdx > max/2 && i > 0 {
		r, size := utf8.DecodeLastRuneInString(prefix[:i])
		if r == '\n' {
			return prefix[:i-size], true
		}
		i -= size
		runeIdx--
	}
	return prefix, true
}

// TruncateBytes 按字节上限截断文本，并保证结果落在 UTF-8 字符边界上。
func TruncateBytes(s string, maxBytes int) (string, bool) {
	if maxBytes <= 0 {
		if s == "" {
			return "", false
		}
		return "", true
	}
	if len(s) <= maxBytes {
		return s, false
	}
	i := maxBytes
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i], true
}

// RuneCount 返回字符串的字符数，不产生额外分配。
func RuneCount(s string) int {
	return utf8.RuneCountInString(s)
}
