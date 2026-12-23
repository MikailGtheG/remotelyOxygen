package desktop

import (
	"fmt"
	"testing"
)

func actsString(a []KeyAction) string { return fmt.Sprint(a) }

func TestParseKeys(t *testing.T) {
	cases := []struct {
		in   string
		esc  bool
		want string
	}{
		{"^a", true, "[v11↓ v41↓ v41↑ v11↑]"},
		{"%{F4}", true, "[v12↓ v73↓ v73↑ v12↑]"},
		{"+{TAB}", true, "[v10↓ v09↓ v09↑ v10↑]"},
		{"{ENTER 2}", true, "[v0D↓ v0D↑ v0D↓ v0D↑]"},
		{"{+}{^}{%}{~}{{}{}}", true, "['+' '^' '%' '~' '{' '}']"},
		{"ab~", true, "['a' 'b' v0D↓ v0D↑]"},
		{"{CAD}", true, "[CAD]"},
		{"^+{ESC}", true, "[v11↓ v10↓ v1B↓ v1B↑ v10↑ v11↑]"},
		{"{WIN}", true, "[v5B↓ v5B↑]"},
		{"%{TAB}", true, "[v12↓ v09↓ v09↑ v12↑]"},
		{"#e", true, "[v5B↓ v45↓ v45↑ v5B↑]"},
		{"#r", true, "[v5B↓ v52↓ v52↑ v5B↑]"},
		{"^(ac)", true, "[v11↓ 'a' 'c' v11↑]"},
		{"ß€", true, "['ß' '€']"},
		{"a{b}+1^%", false, "['a' '{' 'b' '}' '+' '1' '^' '%']"},
		{"x\ny", false, "['x' v0D↓ v0D↑ 'y']"},
	}
	for _, c := range cases {
		got, err := ParseKeys(c.in, c.esc)
		if err != nil {
			t.Errorf("%q: Fehler %v", c.in, err)
			continue
		}
		if s := actsString(got); s != c.want {
			t.Errorf("%q (esc=%v):\n got %s\nwant %s", c.in, c.esc, s, c.want)
		}
	}
}

func TestParseKeysErrors(t *testing.T) {
	for _, in := range []string{"{FOO}", "{ENTER", "^", "(ab", "+"} {
		if _, err := ParseKeys(in, true); err == nil {
			t.Errorf("%q: Fehler erwartet", in)
		}
	}
}

func TestCodeToScan(t *testing.T) {
	want := map[string]ScanKey{
		"KeyA": {0x1E, false}, "KeyQ": {0x10, false}, "KeyZ": {0x2C, false}, "KeyM": {0x32, false},
		"Digit1": {0x02, false}, "Digit0": {0x0B, false}, "F1": {0x3B, false}, "F10": {0x44, false},
		"F12": {0x58, false}, "ArrowLeft": {0x4B, true}, "AltRight": {0x38, true}, "MetaLeft": {0x5B, true},
		"IntlBackslash": {0x56, false}, "Minus": {0x0C, false},
	}
	for code, w := range want {
		if got, ok := CodeToScan[code]; !ok || got != w {
			t.Errorf("%s: got %+v want %+v", code, got, w)
		}
	}
}

func TestIsLock(t *testing.T) {
	for keys, want := range map[string]bool{"#l": true, "#r": false, "^l": false, "l": false, "#(lr)": false} {
		acts, err := ParseKeys(keys, true)
		if err != nil || IsLock(acts) != want {
			t.Errorf("%s: %v, %v", keys, acts, err)
		}
	}
}
