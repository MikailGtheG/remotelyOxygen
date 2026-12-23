package desktop

import "testing"

func TestAnalysePrompt(t *testing.T) {
	names := accountNames(`PC1\anna`, "PC1", "Anna Muster")
	logon := func(e uiElement) uiElement { e.process, e.usable = "LogonUI.exe", true; return e }
	pw := logon(uiElement{name: "Kennwort", id: "PasswordField", kind: uiEdit, password: true})
	cases := []struct {
		title string
		list  []uiElement
		want  promptView
	}{
		{"leer", nil, promptView{password: -1, user: -1, tile: -1}},
		{"Benutzername und Kennwort", []uiElement{logon(uiElement{name: "Benutzername", kind: uiEdit}), pw},
			promptView{kind: "password", password: 1, user: 0, tile: -1}},
		{"gesperrt, voller Name", []uiElement{logon(uiElement{name: "anna muster ", kind: uiText}), pw},
			promptView{kind: "password", password: 1, user: -1, tile: -1, match: true}},
		{"anderes Konto, unseres als Kachel", []uiElement{logon(uiElement{name: "Ben", kind: uiText}), pw, logon(uiElement{name: "anna", kind: uiListItem})},
			promptView{kind: "password", password: 1, user: -1, tile: 2}},
		{"PIN", []uiElement{logon(uiElement{name: "PIN", kind: uiEdit, password: true})},
			promptView{kind: "pin", password: 0, user: -1, tile: -1}},
		{"UAC", []uiElement{{name: `PC1\anna`, kind: uiText, process: "consent.exe", usable: true}, {name: "Kennwort", kind: uiEdit, password: true, process: "consent.exe", usable: true}},
			promptView{kind: "password", uac: true, password: 1, user: -1, tile: -1, match: true}},
		{"fremdes Programm", []uiElement{{name: "Kennwort", kind: uiEdit, password: true, process: "evil.exe", usable: true}},
			promptView{password: -1, user: -1, tile: -1}},
		{"unsichtbar", []uiElement{{name: "Kennwort", kind: uiEdit, password: true, process: "LogonUI.exe"}},
			promptView{password: -1, user: -1, tile: -1}},
	}
	for _, c := range cases {
		if got := analysePrompt(c.list, names); got != c.want {
			t.Errorf("%s: %+v, erwartet %+v", c.title, got, c.want)
		}
	}
}
