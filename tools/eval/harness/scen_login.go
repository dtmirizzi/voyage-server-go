package main

import (
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/testclient"
)

// login logs the fixture's account in on the login server and runs the steps.
func login(s *Session, steps func()) {
	s.OpenLogin()
	if s.Err != nil {
		return
	}
	s.Send("login", opcodes.Recv_LOGIN_PASSWORD, testclient.BuildLoginPasswordPayload(s.F.Account, fixturePassword, s.F.hwid()))
	s.Send("serverlist", opcodes.Recv_SERVERLIST_REQUEST, nil)
	s.Send("charlist", opcodes.Recv_CHARLIST_REQUEST, testclient.BuildCharListPayload(0, uint8(s.F.Channel)))
	steps()
}

func loginScenarios() []Scenario {
	var out []Scenario
	add := func(id string, run func(*Session)) {
		out = append(out, Scenario{ID: "login/" + id, Group: "login", Char: beginner(100000000), Alone: true, Run: func(s *Session) {
			s.wholeLogin = true
			run(s)
		}})
	}
	add("enter", func(s *Session) { s.EnterWorld(true) })
	creds := func(id string, name, pass func(*Session) string) {
		add("password/"+id, func(s *Session) {
			s.OpenLogin()
			s.Send("login", opcodes.Recv_LOGIN_PASSWORD, testclient.BuildLoginPasswordPayload(name(s), pass(s), s.F.hwid()))
			s.Send("serverlist", opcodes.Recv_SERVERLIST_REQUEST, nil)
		})
	}
	own := func(s *Session) string { return s.F.Account }
	lit := func(v string) func(*Session) string { return func(*Session) string { return v } }
	creds("wrong", own, lit("nope"))
	creds("empty", own, lit(""))
	creds("unknown", func(s *Session) string { return "new" + s.F.Account }, lit("abcdefg1"))
	creds("longname", lit("abcdefghijklmnopqrstuvwxyz"), lit("x"))
	creds("noname", lit(""), lit("x"))
	add("password/twice", func(s *Session) {
		login(s, func() {
			s.Send("again", opcodes.Recv_LOGIN_PASSWORD, testclient.BuildLoginPasswordPayload(s.F.Account, fixturePassword, s.F.hwid()))
		})
	})
	simple := func(id string, op opcodes.RecvOpcode, payload func(*Session) []byte) {
		add(id, func(s *Session) { login(s, func() { s.Send(id, op, payload(s)) }) })
	}
	name := func(n string) func(*Session) []byte {
		return func(*Session) []byte { p := w(); p.WriteMapleString(n); return p.Bytes() }
	}
	for _, n := range []string{"Freshname", "ab", "abc", "abcdefghijkl", "abcdefghijklm", "bad name", "admin", "GMfoo", "fuck", "Ev-1", "", "123456", "Ünï"} {
		simple("checkname/"+n, opcodes.Recv_CHECK_CHAR_NAME, name(n))
	}
	create := func(job, face, hair, color, skin, top, bottom, shoes, weapon, gender int) func(*Session) []byte {
		return func(s *Session) []byte {
			p := w()
			p.WriteMapleString("C" + s.F.Name)
			for _, v := range []int{job, face, hair, color, skin, top, bottom, shoes, weapon} {
				p.WriteInt(int32(v))
			}
			p.WriteByteInt(gender)
			return p.Bytes()
		}
	}
	simple("create/adventurer", opcodes.Recv_CREATE_CHAR, create(1, 20000, 30000, 0, 0, 1040002, 1060002, 1072001, 1302000, 0))
	simple("create/cygnus", opcodes.Recv_CREATE_CHAR, create(0, 20000, 30000, 0, 0, 1042167, 1062115, 1072383, 1302000, 0))
	simple("create/aran", opcodes.Recv_CREATE_CHAR, create(2, 20000, 30000, 0, 0, 1042167, 1062115, 1072383, 1442079, 0))
	simple("create/female", opcodes.Recv_CREATE_CHAR, create(1, 21000, 31000, 0, 0, 1041002, 1061002, 1072001, 1322005, 1))
	simple("create/badjob", opcodes.Recv_CREATE_CHAR, create(7, 20000, 30000, 0, 0, 1040002, 1060002, 1072001, 1302000, 0))
	simple("create/badweapon", opcodes.Recv_CREATE_CHAR, create(1, 20000, 30000, 0, 0, 1040002, 1060002, 1072001, 1472068, 0))
	simple("create/badhair", opcodes.Recv_CREATE_CHAR, create(1, 20000, 39999, 0, 0, 1040002, 1060002, 1072001, 1302000, 0))
	cid := func(f func(*Session) int32) func(*Session) []byte {
		return func(s *Session) []byte {
			p := w()
			p.WriteMapleString("000000")
			p.WriteInt(f(s))
			return p.Bytes()
		}
	}
	self := func(s *Session) int32 { return s.F.CharID }
	other := func(*Session) int32 { return 1 }
	simple("delete/own", opcodes.Recv_DELETE_CHAR, cid(self))
	simple("delete/notmine", opcodes.Recv_DELETE_CHAR, cid(other))
	for _, v := range []struct {
		id string
		f  func(*Session) int32
	}{{"notmine", other}, {"negative", func(*Session) int32 { return -1 }}} {
		add("select/"+v.id, func(s *Session) {
			login(s, func() {
				s.Send("select", opcodes.Recv_CHAR_SELECT, testclient.BuildCharSelectPayload(v.f(s), s.F.macs(), s.F.host()))
			})
		})
	}
	bytes := func(b ...byte) func(*Session) []byte { return func(*Session) []byte { return b } }
	for i, b := range [][]byte{{}, {0}, {1}, {2}} {
		n := string(rune('a' + i))
		simple("afterlogin/"+n, opcodes.Recv_AFTER_LOGIN, bytes(b...))
		simple("tos/"+n, opcodes.Recv_ACCEPT_TOS, bytes(b...))
		simple("gender/"+n, opcodes.Recv_SET_GENDER, bytes(1, byte(i)))
		simple("registerpin/"+n, opcodes.Recv_REGISTER_PIN, bytes(append(b, 4, 0, '1', '2', '3', '4')...))
	}
	simple("serverstatus", opcodes.Recv_SERVERSTATUS_REQUEST, bytes(0, 0))
	simple("serverstatus/badworld", opcodes.Recv_SERVERSTATUS_REQUEST, bytes(99, 0))
	simple("serverlist/again", opcodes.Recv_SERVERLIST_REREQUEST, bytes())
	simple("charlist/badworld", opcodes.Recv_CHARLIST_REQUEST, bytes(2, 9, 0, 0, 0, 0, 0))
	simple("charlist/badchannel", opcodes.Recv_CHARLIST_REQUEST, bytes(2, 0, 99, 0, 0, 0, 0))
	simple("relog", opcodes.Recv_RELOG, bytes())
	simple("viewall", opcodes.Recv_VIEW_ALL_CHAR, bytes())
	simple("guest", opcodes.Recv_GUEST_LOGIN, bytes())
	return out
}
