package script

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/dtmirizzi/voyage-go/character"
)

// jobRef is the parameter of methods that take a Job. Using null fails, as in Java.
type jobRef struct{ *character.Job }

func jobHandle(id int32) handle {
	job := character.Job(id)
	return handle{jobRef{&job}, methods{
		"getId":       {func() int32 { return id }},
		"getJobNiche": {job.Niche},
	}}
}

// javaClass matches what scripts do with the global Java. The class is empty for anything
// but Java.type with a literal.
var javaClass = regexp.MustCompile(`\bJava\.\w+(?:\(\s*['"]([^'"]+)['"]\s*\))?`)

// javaClasses are the classes that scripts can look up, with their static methods.
var javaClasses = map[string]methods{
	"constants.game.GameConstants": gameConstants,
}

// javaGlobal is the global Java, of which GraalJS scripts use type. The classes that are
// not ported throw when they are looked up, not when they are used.
var javaGlobal = methods{
	"type": {func(class string) methods {
		if found, ok := javaClasses[class]; ok {
			return found
		}
		panic(fmt.Sprintf("Java.type('%s') is not ported yet", class))
	}},
}

// gameConstants is what scripts can use of constants/game/GameConstants.java.
var gameConstants = notPorted([]string{
	"getHallOfFameBranch", "getMonsterHP", "getOverallJobRankByScriptId", "isHallOfFameMap",
	"isMedalQuest", "isMerchantLocked", "isPodiumHallOfFameMap", "isPqSkillMap", "parseNumber",
}).extend(methods{
	"getHallOfFameMapid": {func(job jobRef) int32 { return hallOfFameMap(*job.Job) }},
	"getJobBranch":       {func(job jobRef) int32 { return job.Branch() }},
	"getJobMaxLevel":     {func(job jobRef) int32 { return jobMaxLevel(*job.Job) }},
	"getJobName":         {jobName},
	"getSkillBook":       {func(job int32) int32 { return int32(character.Job(job).SkillBook()) }},
	"hasSPTable":         {func(job jobRef) bool { return job.HasSPTable() }},
	"isAran":             {isAran},
	"isAranSkills":       {func(skill int32) bool { return aranSkills[skill] }},
	"isCygnus":           {func(job int32) bool { return character.Job(job).IsCygnus() }},
	"isHiddenSkills":     {character.IsHiddenSkill},

	"isAriantColiseumArena": {func(id int32) bool { return id/1000 == 980010 && id%10 == 1 }},
	"isAriantColiseumLobby": {func(id int32) bool { return id/1000 == 980010 && id%10 == 0 }},
	"isDojoBossArea":        {func(id int32) bool { return id >= 925020000 && id <= 925033804 && id/100%100%6 > 0 }},
	"isFreeMarketRoom":      {func(id int32) bool { return id/1000000 == 910 && id > 910000000 }},

	"numberWithCommas": {numberWithCommas},
	"ordinal":          {ordinal},
})

// isAran differs from Job.IsAran, for Evan (2001).
// Port of constants/game/GameConstants.java isAran.
func isAran(job int32) bool {
	return job == 2000 || job >= 2100 && job <= 2112
}

// Port of constants/game/GameConstants.java getHallOfFameMapid.
func hallOfFameMap(job character.Job) int32 {
	switch {
	case job.IsCygnus():
		return 130000100
	case isAran(int32(job)):
		return 140010110
	case job.IsA(character.Warrior):
		return 102000004
	case job.IsA(character.Magician):
		return 101000004
	case job.IsA(character.Bowman):
		return 100000204
	case job.IsA(character.Thief):
		return 103000008
	case job.IsA(character.Pirate):
		return 120000105
	}
	return 130000110
}

// Port of constants/game/GameConstants.java getJobMaxLevel.
func jobMaxLevel(job character.Job) int32 {
	switch job.Branch() {
	case 0:
		return 10
	case 1:
		return 30
	case 2:
		return 70
	case 3:
		return 120
	}
	if job.IsCygnus() {
		return 120
	}
	return 200
}

// jobName is the name of the enum in Java, so "Fp_wizard" for 210, or "" for no job.
// Port of constants/game/GameConstants.java getJobName.
func jobName(id int32) string {
	job, ok := character.JobByID(id)
	if !ok {
		return ""
	}
	name := strings.ToLower(strings.TrimRight(job.String(), "0123456789"))
	return strings.ToUpper(name[:1]) + name[1:]
}

// Port of constants/game/GameConstants.java ordinal, which fails below zero.
func ordinal(n int32) string {
	suffix := [...]string{"th", "st", "nd", "rd", "th", "th", "th", "th", "th", "th"}[n%10]
	if n%100 >= 11 && n%100 <= 13 {
		suffix = "th"
	}
	return strconv.Itoa(int(n)) + suffix
}
