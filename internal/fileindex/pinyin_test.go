package fileindex

import "testing"

func TestLookupPinyin(t *testing.T) {
	cases := []struct {
		r    rune
		want string
	}{
		{'中', "zhong"},
		{'文', "wen"},
		{'微', "wei"},
		{'信', "xin"},
		{'〇', "ling"},
		{'㐀', "qiu"},
		{'𠀀', "he"},
		{'A', ""},
		{'0', ""},
		{-1, ""},
	}
	for _, tc := range cases {
		if got := lookupPinyin(tc.r); got != tc.want {
			t.Errorf("lookupPinyin(%U %q) = %q, want %q", tc.r, tc.r, got, tc.want)
		}
	}
}
