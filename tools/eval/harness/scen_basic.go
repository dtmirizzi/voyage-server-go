package main

func scenarios() []Scenario {
	return []Scenario{
		{ID: "login/enter", Group: "login", Run: func(s *Session) { s.EnterWorld(true) }},
		{ID: "chat/plain", Group: "chat", Run: func(s *Session) {
			s.EnterWorld(false)
			s.Chat("say", "hello there")
		}},
	}
}
