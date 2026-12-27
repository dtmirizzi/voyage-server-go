package character

import (
	"slices"
	"testing"
)

// jobLines is every path of advancement in v83, first job first.
var jobLines = [][]Job{
	{Beginner},
	{Warrior, Fighter, Crusader, Hero},
	{Warrior, Page, WhiteKnight, Paladin},
	{Warrior, Spearman, DragonKnight, DarkKnight},
	{Magician, FPWizard, FPMage, FPArchmage},
	{Magician, ILWizard, ILMage, ILArchmage},
	{Magician, Cleric, Priest, Bishop},
	{Bowman, Hunter, Ranger, Bowmaster},
	{Bowman, Crossbowman, Sniper, Marksman},
	{Thief, Assassin, Hermit, NightLord},
	{Thief, Bandit, ChiefBandit, Shadower},
	{Pirate, Brawler, Marauder, Buccaneer},
	{Pirate, Gunslinger, Outlaw, Corsair},
	{MapleLeafBrigadier},
	{GM, SuperGM},
	{Noblesse},
	{DawnWarrior1, DawnWarrior2, DawnWarrior3, DawnWarrior4},
	{BlazeWizard1, BlazeWizard2, BlazeWizard3, BlazeWizard4},
	{WindArcher1, WindArcher2, WindArcher3, WindArcher4},
	{NightWalker1, NightWalker2, NightWalker3, NightWalker4},
	{ThunderBreaker1, ThunderBreaker2, ThunderBreaker3, ThunderBreaker4},
	{Legend, Evan},
	{Aran1, Aran2, Aran3, Aran4},
	{Evan1, Evan2, Evan3, Evan4, Evan5, Evan6, Evan7, Evan8, Evan9, Evan10},
}

// TestIsA checks every pair of jobs: a job is itself and what it advanced from, and
// nothing else.
func TestIsA(t *testing.T) {
	want := make(map[[2]Job]bool)
	seen := make(map[Job]bool)
	for _, line := range jobLines {
		for i, j := range line {
			seen[j] = true
			for _, base := range line[:i+1] {
				want[[2]Job{j, base}] = true
			}
		}
	}
	want[[2]Job{Legend, Evan}] = true // Java quirk: 2001/10 ends in 0, so it acts as a first job

	if len(seen) != len(jobNames) {
		t.Fatalf("jobLines has %d jobs, jobNames %d", len(seen), len(jobNames))
	}
	for j := range jobNames {
		for base := range jobNames {
			if got := j.IsA(base); got != want[[2]Job{j, base}] {
				t.Errorf("%v.IsA(%v) = %v", j, base, got)
			}
		}
	}
}

func TestJobByID(t *testing.T) {
	if j, ok := JobByID(2218); !ok || j != Evan10 || j.String() != "EVAN10" {
		t.Errorf("JobByID(2218) = %v, %v", j, ok)
	}
	for _, id := range []int32{-1, 1, 113, 600, 2219, 9999} {
		if _, ok := JobByID(id); ok {
			t.Errorf("JobByID(%d) is known", id)
		}
	}
	if s := Job(113).String(); s != "113" {
		t.Errorf("unknown job prints %q", s)
	}
}

func TestJobProperties(t *testing.T) {
	tests := []struct {
		job              Job
		styleDex, style  Job // Style(StyleDex), Style(StyleStr)
		niche, typ       int32
		branch           int32
		book             int
		maxJob, maxClass int32
		cygnus, aran     bool
		beginner, gm, sp bool
	}{
		{job: Beginner, maxJob: 10, maxClass: 200, beginner: true},
		{job: Warrior, styleDex: Warrior, style: Warrior, niche: 1, branch: 1, maxJob: 30, maxClass: 200},
		{job: Paladin, styleDex: Warrior, style: Warrior, niche: 1, branch: 4, maxJob: 200, maxClass: 200},
		{job: Cleric, styleDex: Magician, style: Magician, niche: 2, branch: 2, maxJob: 70, maxClass: 200},
		{job: Bowman, styleDex: Bowman, style: Bowman, niche: 3, branch: 1, maxJob: 30, maxClass: 200},
		{job: Ranger, styleDex: Bowman, style: Bowman, niche: 3, branch: 3, maxJob: 120, maxClass: 200},
		{job: Marksman, styleDex: Crossbowman, style: Crossbowman, niche: 3, branch: 4, maxJob: 200, maxClass: 200},
		{job: Bandit, styleDex: Thief, style: Thief, niche: 4, branch: 2, maxJob: 70, maxClass: 200},
		{job: Pirate, styleDex: Gunslinger, style: Brawler, niche: 5, branch: 1, maxJob: 30, maxClass: 200},
		{job: MapleLeafBrigadier, niche: 8, branch: 1, maxJob: 30, maxClass: 200, gm: true},
		{job: SuperGM, niche: 9, branch: 2, maxJob: 70, maxClass: 200, gm: true},
		{job: Noblesse, typ: 1, maxJob: 10, maxClass: 120, cygnus: true, beginner: true},
		{job: DawnWarrior4, styleDex: Warrior, style: Warrior, niche: 1, typ: 1, branch: 4, maxJob: 120, maxClass: 120, cygnus: true},
		{job: WindArcher2, styleDex: Bowman, style: Bowman, niche: 3, typ: 1, branch: 2, maxJob: 70, maxClass: 120, cygnus: true},
		{job: ThunderBreaker1, styleDex: Gunslinger, style: Brawler, niche: 5, typ: 1, branch: 1, maxJob: 30, maxClass: 120, cygnus: true},
		{job: Legend, typ: 2, maxJob: 10, maxClass: 200, aran: true, beginner: true},
		{job: Evan, typ: 2, branch: 3, maxJob: 120, maxClass: 200, aran: true, sp: true},
		{job: Aran4, styleDex: Warrior, style: Warrior, niche: 1, typ: 2, branch: 4, maxJob: 200, maxClass: 200, aran: true},
		{job: Evan1, styleDex: Magician, style: Magician, niche: 2, typ: 2, branch: 1, maxJob: 30, maxClass: 200, sp: true},
		{job: Evan2, styleDex: Magician, style: Magician, niche: 2, typ: 2, branch: 2, book: 1, maxJob: 70, maxClass: 200, sp: true},
		{job: Evan10, styleDex: Magician, style: Magician, niche: 2, typ: 2, branch: 10, book: 9, maxJob: 200, maxClass: 200, sp: true},
	}
	for _, tt := range tests {
		j := tt.job
		if a, b := j.Style(StyleDex), j.Style(StyleStr); a != tt.styleDex || b != tt.style {
			t.Errorf("%v: styles %v, %v", j, a, b)
		}
		if j.Niche() != tt.niche || j.Type() != tt.typ || j.Branch() != tt.branch || j.SkillBook() != tt.book {
			t.Errorf("%v: niche %d type %d branch %d book %d", j, j.Niche(), j.Type(), j.Branch(), j.SkillBook())
		}
		if j.MaxJobLevel() != tt.maxJob || j.MaxClassLevel() != tt.maxClass {
			t.Errorf("%v: max levels %d, %d", j, j.MaxJobLevel(), j.MaxClassLevel())
		}
		if j.IsCygnus() != tt.cygnus || j.IsAran() != tt.aran || j.IsBeginner() != tt.beginner || j.IsGM() != tt.gm || j.HasSPTable() != tt.sp {
			t.Errorf("%v: cygnus %v aran %v beginner %v gm %v sp %v", j, j.IsCygnus(), j.IsAran(), j.IsBeginner(), j.IsGM(), j.HasSPTable())
		}
	}
}

func TestJobBy5ByteEncoding(t *testing.T) {
	want := map[int32]Job{
		1: Beginner, 2: Warrior, 4: Magician, 8: Bowman, 16: Thief, 32: Pirate, 1024: Noblesse,
		2048: DawnWarrior1, 4096: BlazeWizard1, 8192: WindArcher1, 16384: NightWalker1, 32768: ThunderBreaker1, 3: Beginner,
	}
	for encoded, job := range want {
		if got := JobBy5ByteEncoding(encoded); got != job {
			t.Errorf("JobBy5ByteEncoding(%d) = %v, want %v", encoded, got, job)
		}
	}
}

func TestSkills(t *testing.T) {
	var s Skills
	s.Change(2001005, Skill{Level: 1, Expiration: -1})
	s.Change(1001004, Skill{Level: 0, MasterLevel: 10})
	s.Change(2001005, Skill{Level: 5})
	s.Change(9, Skill{Level: 1})
	s.Change(9, Skill{Level: -1})
	if ids := s.IDs(); !slices.Equal(ids, []int32{2001005, 1001004}) || s.Len() != 2 {
		t.Errorf("ids %v", ids)
	}
	if got, ok := s.Get(2001005); !ok || got.Level != 5 {
		t.Errorf("skill %v, %v", got, ok)
	}
	if got, ok := s.Get(9); ok || got != (Skill{}) {
		t.Errorf("removed skill %v, %v", got, ok)
	}

	for id, want := range map[int32]bool{1121000: true, 1111002: false, 22121000: false, 22170001: true, 22181003: true, 22171000: false, 21120009: true} {
		if IsFourthJobSkill(id) != want {
			t.Errorf("IsFourthJobSkill(%d) = %v", id, !want)
		}
	}
	if !IsBeginnerSkill(20001004) || IsBeginnerSkill(1001004) {
		t.Error("IsBeginnerSkill")
	}
	if !IsHiddenSkill(21120010) || IsHiddenSkill(21120002) {
		t.Error("IsHiddenSkill")
	}
}
