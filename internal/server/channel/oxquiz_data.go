package channel

import (
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

const oxQuizOpcode = opcodes.Send_OX_QUIZ

// OXAnswer is the answer of a question of Etc/OXQuiz.img: 0 is O, 1 is X.
// Port of server/events/gm/OxQuiz.java getOXAnswer.
func (a *Assets) OXAnswer(round, question int) (int, bool) {
	quiz := a.oxQuiz()
	if quiz == nil {
		return 0, false
	}
	n := quiz.ChildByPath(strconv.Itoa(round) + "/" + strconv.Itoa(question) + "/a")
	if n == nil {
		return 0, false
	}
	return data.GetInt(n), true
}
