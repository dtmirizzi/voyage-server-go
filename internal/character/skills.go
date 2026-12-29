package character

// Skill is how far a character has a skill.
// Port of client/Character.java SkillEntry.
type Skill struct {
	Level       int8
	MasterLevel int32
	Expiration  int64 // Unix milliseconds, -1 for never
}

// Skills is the skills a character has, by skill id, in the order they were learned.
// Port of the skills map of client/Character.java. The zero value is empty.
type Skills struct {
	m orderedMap[int32, Skill]
}

// Get returns a skill, and whether the character has it. A skill the character does
// not have has level and master level 0, as in client/Character.java getSkillLevel
// and getMasterLevel.
func (s *Skills) Get(skillID int32) (Skill, bool) {
	return s.m.get(skillID)
}

// Change sets a skill, or removes it when the level is negative.
// Port of client/Character.java changeSkillLevel, which on removal also deletes the
// row (DeleteSkillSQL).
func (s *Skills) Change(skillID int32, skill Skill) {
	if skill.Level > -1 {
		s.m.put(skillID, skill)
	} else {
		s.m.remove(skillID)
	}
}

// IDs returns the skill ids in the order they were learned.
func (s *Skills) IDs() []int32 {
	return append([]int32(nil), s.m.keys...)
}

// Len returns the number of skills.
func (s *Skills) Len() int { return s.m.len() }

// SkillJob returns the job a skill belongs to. Port of the constructor of client/Skill.java.
func SkillJob(skillID int32) Job {
	return Job(skillID / 10000)
}

// IsFourthJobSkill reports whether a skill has a master level.
// Port of client/Skill.java isFourthJob.
func IsFourthJobSkill(skillID int32) bool {
	job := SkillJob(skillID)
	if job == Evan4 {
		return false
	}
	switch skillID {
	case 22170001, 22171003, 22171004, 22181002, 22181003:
		return true
	}
	return job%10 == 2
}

// IsBeginnerSkill reports whether a skill is a beginner's.
// Port of client/Skill.java isBeginnerSkill.
func IsBeginnerSkill(skillID int32) bool {
	return skillID%10000000 < 10000
}

// IsHiddenSkill reports whether the client is not told about a skill.
// Port of constants/game/GameConstants.java isHiddenSkills.
func IsHiddenSkill(skillID int32) bool {
	switch skillID {
	case 21110007, 21110008, 21120009, 21120010: // Aran's double and triple swings
		return true
	}
	return false
}

// MaxSkillMacros is how many macros a character has.
const MaxSkillMacros = 5

// SkillMacro is up to three skills on one key. Port of client/SkillMacro.java.
type SkillMacro struct {
	Skill1, Skill2, Skill3 int32
	Name                   string
	Shout                  int32
	Position               int32
}
