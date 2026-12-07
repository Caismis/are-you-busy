package category

import "testing"

func TestOf(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Code.exe", Work},
		{"code.exe", Work},
		{"CODE.EXE", Work},
		{`C:\Program Files\Microsoft VS Code\Code.exe`, Work},
		{`C:/Program Files/WeChat/WeChat.exe`, Communication},
		{"WeChat", Communication},
		{"  wechat.exe  ", Communication},
		{"Spotify.exe", Entertainment},
		{"unknown-app.exe", Other},
		{"", Other},
		{`C:\`, Other},
		{"explorer.exe", Work},
	}
	for _, tc := range cases {
		if got := Of(tc.in); got != tc.want {
			t.Errorf("Of(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTableValuesAreValid(t *testing.T) {
	valid := map[string]bool{Work: true, Communication: true, Entertainment: true, Other: true}
	for name, c := range table {
		if !valid[c] {
			t.Errorf("table[%q] = %q, invalid category", name, c)
		}
		if name != normalize(name) {
			t.Errorf("table key %q is not normalized", name)
		}
	}
}
