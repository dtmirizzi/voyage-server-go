package admin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const settingsFile = `worlds:
    #Properties for Scania 0
  - flag: 0
    server_message: "Say \"hi\""     # shown at the top
    event_message: 'It''s on'
    exp_rate: 10            # fast
    #Properties for Bera 1
  - flag: 1
    exp_rate: 2

server:
    #Database
    DB_HOST: localhost                  # where
    DB_PASS: "hunter2"
    API_TOKEN:
    #Rates
    #more about rates
    USE_X: true
    WEIGHT: 1.5
    LIMIT: 20   #no room
    NOTICE: hello
    QUOTED: 'a b'
    HOSTS:
        - one
        - two
    AFTER: 1
other:
    ignored: 1
`

func settingsAPI(t *testing.T, content string) (*adminAPI, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return signedInAPI(t, Config{ConfigPath: path}, nil, nil), path
}

func TestSettingsAreReadByWorldAndHeading(t *testing.T) {
	a, path := settingsAPI(t, settingsFile)
	out := a.ok("GET", "/api/settings", nil)
	if out["file"] != path {
		t.Errorf("file %v", out["file"])
	}
	set := out["settings"].(map[string]any)
	worlds := set["worlds"].([]any)
	if len(worlds) != 2 {
		t.Fatalf("worlds: %v", worlds)
	}
	scania := worlds[0].(map[string]any)
	fields := scania["fields"].(map[string]any)
	value := func(key string) any { return fields[key].(map[string]any)["value"] }
	if scania["name"] != "Scania" || worlds[1].(map[string]any)["name"] != "Bera" {
		t.Errorf("names: %v", worlds)
	}
	if value("server_message") != `Say "hi"` || value("event_message") != "It's on" || value("exp_rate") != "10" {
		t.Errorf("fields: %v", fields)
	}
	if n := fields["server_message"].(map[string]any)["note"]; n != "shown at the top" {
		t.Errorf("note %q", n)
	}

	var shown []string
	for _, g := range set["groups"].([]any) {
		m := g.(map[string]any)
		s := m["title"].(string)
		for _, n := range m["notes"].([]any) {
			s += "/" + n.(string)
		}
		s += ":"
		for _, o := range m["options"].([]any) {
			opt := o.(map[string]any)
			s += " " + opt["key"].(string) + "=" + opt["kind"].(string) + ":" + opt["value"].(string)
			if opt["secret"] == true {
				b, _ := json.Marshal(opt["set"])
				s += "secret " + string(b)
			}
		}
		shown = append(shown, s)
	}
	want := []string{
		"Database: DB_HOST=text:localhost DB_PASS=text:secret true API_TOKEN=block:secret false",
		"Rates/more about rates: USE_X=bool:true WEIGHT=number:1.5 LIMIT=int:20 NOTICE=text:hello QUOTED=text:a b HOSTS=block:- one\n- two AFTER=int:1",
	}
	if strings.Join(shown, "|") != strings.Join(want, "|") {
		t.Errorf("groups:\n got %q\nwant %q", shown, want)
	}
}

func TestSettingsChangeOnlyTheirOwnLines(t *testing.T) {
	a, path := settingsAPI(t, settingsFile)
	out := a.ok("PUT", "/api/settings", `{"server":{"DB_HOST":"db","USE_X":false,"WEIGHT":2,"LIMIT":1234567,"NOTICE":"on","QUOTED":"it's","AFTER":1},`+
		`"worlds":[{"index":0,"fields":{"server_message":"a \\ \"b\"","travel_rate":3}},{"index":1,"fields":{"exp_rate":4}},"junk"]}`)
	// AFTER already is 1, so it is no change.
	if out["changed"] != 9.0 {
		t.Errorf("changed %v", out["changed"])
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := settingsFile
	for _, r := range [][2]string{
		{`DB_HOST: localhost                  # where`, `DB_HOST: db                         # where`},
		{`USE_X: true`, `USE_X: false`},
		{`WEIGHT: 1.5`, `WEIGHT: 2.0`},
		{`LIMIT: 20   #no room`, `LIMIT: 1234567 #no room`},
		{`NOTICE: hello`, `NOTICE: "on"`},
		{`QUOTED: 'a b'`, `QUOTED: 'it''s'`},
		{`server_message: "Say \"hi\""     # shown at the top`, `server_message: "a \\ \"b\""     # shown at the top`},
		{`exp_rate: 10            # fast`, "exp_rate: 10            # fast\n    travel_rate: 3"},
		{`exp_rate: 2`, `exp_rate: 4`},
	} {
		want = strings.Replace(want, r[0], r[1], 1)
	}
	if string(got) != want {
		t.Errorf("file:\n%s\nwant:\n%s", got, want)
	}
	if was, _ := os.ReadFile(path + ".before-admin"); string(was) != settingsFile {
		t.Error("the old file was not kept")
	}
	// What was written reads back as it was asked for.
	fields := out["settings"].(map[string]any)["worlds"].([]any)[0].(map[string]any)["fields"].(map[string]any)
	if v := fields["server_message"].(map[string]any)["value"]; v != `a \ "b"` {
		t.Errorf("read back %q", v)
	}
}

func TestSettingsPlainTextIsQuotedOnlyWhenItMustBe(t *testing.T) {
	for in, want := range map[string]string{
		// words that only contain a YAML word stay plain
		"come on in": "come on in", "yesterday": "yesterday", "nothing": "nothing",
		"on": `"on"`, "No": `"No"`, "null": `"null"`, "~": `"~"`, "": `""`, "12": `"12"`, "true": `"true"`,
		"-a": `"-a"`, ",a": `",a"`, "|a": `"|a"`, "a: b": `"a: b"`, "a #b": `"a #b"`, "a:": `"a:"`, " a": `" a"`,
	} {
		got, err := writtenValue("text", "old", in, "K")
		if err != nil || got != want {
			t.Errorf("%q written %s (%v), want %s", in, got, err, want)
		}
	}
}

func TestSettingsRefusals(t *testing.T) {
	a, path := settingsAPI(t, settingsFile)
	for body, want := range map[string]string{
		`{"server":{"NOPE":1}}`:                                 "There is no setting called NOPE.",
		`{"server":{"HOSTS":"x"}}`:                              "HOSTS is a list: change it in the file itself.",
		`{"server":{"USE_X":1}}`:                                "USE_X is on or off.",
		`{"server":{"LIMIT":1.5}}`:                              "LIMIT is a whole number.",
		`{"server":{"LIMIT":1e20}}`:                             "LIMIT is a whole number.",
		`{"server":{"LIMIT":"1"}}`:                              "LIMIT is a whole number.",
		`{"server":{"WEIGHT":"1"}}`:                             "WEIGHT is a number.",
		`{"server":{"NOTICE":3}}`:                               "NOTICE is one line of text.",
		`{"server":{"NOTICE":"a\nb"}}`:                          "NOTICE is one line of text.",
		`{"worlds":[{"index":2}]}`:                              "There is no world 2.",
		`{"worlds":[{"fields":{}}]}`:                            "There is no world -1.",
		`{"worlds":[{"index":0,"fields":{"DB_HOST":"x"}}]}`:     "A world has no setting called DB_HOST.",
		`{"worlds":[{"index":0,"fields":{"exp_rate":"x"}}]}`:    "Scania's exp_rate is a whole number.",
		`{"worlds":[{"index":1,"fields":{"quest_rate":true}}]}`: "Bera's quest_rate is a whole number.",
	} {
		a.refuse("PUT", "/api/settings", body, 400, want)
	}
	if got, _ := os.ReadFile(path); string(got) != settingsFile {
		t.Error("a refused change altered the file")
	}
	if _, err := os.Stat(path + ".before-admin"); err == nil {
		t.Error("nothing changed, so no copy")
	}
}

func TestSettingsFileTrouble(t *testing.T) {
	a := signedInAPI(t, Config{ConfigPath: filepath.Join(t.TempDir(), "none.yaml")}, nil, nil)
	a.refuse("GET", "/api/settings", nil, 500, "Could not read settings.")
	a.refuse("PUT", "/api/settings", `{}`, 500, "Could not write settings.")

	// A file whose copy cannot be put beside it is not changed.
	a, path := settingsAPI(t, "server:\n    A: 1\n")
	if err := os.Mkdir(path+".before-admin", 0o700); err != nil {
		t.Fatal(err)
	}
	a.refuse("PUT", "/api/settings", `{"server":{"A":2}}`, 500, "Could not write settings.")
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "A: 1") {
		t.Errorf("file: %s", got)
	}
	if (&Server{}).settingsPath() != "config.yaml" {
		t.Error("the default settings file is config.yaml")
	}
}
