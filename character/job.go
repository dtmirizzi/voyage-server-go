package character

import "strconv"

// Job is a job id. Port of client/Job.java.
type Job int32

// The v83 jobs. Port of the constants of client/Job.java.
const (
	Beginner Job = 0

	Warrior      Job = 100
	Fighter      Job = 110
	Crusader     Job = 111
	Hero         Job = 112
	Page         Job = 120
	WhiteKnight  Job = 121
	Paladin      Job = 122
	Spearman     Job = 130
	DragonKnight Job = 131
	DarkKnight   Job = 132

	Magician    Job = 200
	FPWizard    Job = 210
	FPMage      Job = 211
	FPArchmage  Job = 212
	ILWizard    Job = 220
	ILMage      Job = 221
	ILArchmage  Job = 222
	Cleric      Job = 230
	Priest      Job = 231
	Bishop      Job = 232
	Bowman      Job = 300
	Hunter      Job = 310
	Ranger      Job = 311
	Bowmaster   Job = 312
	Crossbowman Job = 320
	Sniper      Job = 321
	Marksman    Job = 322

	Thief       Job = 400
	Assassin    Job = 410
	Hermit      Job = 411
	NightLord   Job = 412
	Bandit      Job = 420
	ChiefBandit Job = 421
	Shadower    Job = 422

	Pirate     Job = 500
	Brawler    Job = 510
	Marauder   Job = 511
	Buccaneer  Job = 512
	Gunslinger Job = 520
	Outlaw     Job = 521
	Corsair    Job = 522

	MapleLeafBrigadier Job = 800
	GM                 Job = 900
	SuperGM            Job = 910

	Noblesse        Job = 1000
	DawnWarrior1    Job = 1100
	DawnWarrior2    Job = 1110
	DawnWarrior3    Job = 1111
	DawnWarrior4    Job = 1112
	BlazeWizard1    Job = 1200
	BlazeWizard2    Job = 1210
	BlazeWizard3    Job = 1211
	BlazeWizard4    Job = 1212
	WindArcher1     Job = 1300
	WindArcher2     Job = 1310
	WindArcher3     Job = 1311
	WindArcher4     Job = 1312
	NightWalker1    Job = 1400
	NightWalker2    Job = 1410
	NightWalker3    Job = 1411
	NightWalker4    Job = 1412
	ThunderBreaker1 Job = 1500
	ThunderBreaker2 Job = 1510
	ThunderBreaker3 Job = 1511
	ThunderBreaker4 Job = 1512

	Legend Job = 2000
	Evan   Job = 2001
	Aran1  Job = 2100
	Aran2  Job = 2110
	Aran3  Job = 2111
	Aran4  Job = 2112

	Evan1  Job = 2200
	Evan2  Job = 2210
	Evan3  Job = 2211
	Evan4  Job = 2212
	Evan5  Job = 2213
	Evan6  Job = 2214
	Evan7  Job = 2215
	Evan8  Job = 2216
	Evan9  Job = 2217
	Evan10 Job = 2218
)

// MaxJobBranch is the highest job id / 100. Port of client/Job.java getMax.
const MaxJobBranch = 22

// jobNames holds the Java enum names; it is also the set of known jobs.
var jobNames = map[Job]string{
	Beginner: "BEGINNER",
	Warrior:  "WARRIOR",
	Fighter:  "FIGHTER", Crusader: "CRUSADER", Hero: "HERO",
	Page: "PAGE", WhiteKnight: "WHITEKNIGHT", Paladin: "PALADIN",
	Spearman: "SPEARMAN", DragonKnight: "DRAGONKNIGHT", DarkKnight: "DARKKNIGHT",
	Magician: "MAGICIAN",
	FPWizard: "FP_WIZARD", FPMage: "FP_MAGE", FPArchmage: "FP_ARCHMAGE",
	ILWizard: "IL_WIZARD", ILMage: "IL_MAGE", ILArchmage: "IL_ARCHMAGE",
	Cleric: "CLERIC", Priest: "PRIEST", Bishop: "BISHOP",
	Bowman: "BOWMAN",
	Hunter: "HUNTER", Ranger: "RANGER", Bowmaster: "BOWMASTER",
	Crossbowman: "CROSSBOWMAN", Sniper: "SNIPER", Marksman: "MARKSMAN",
	Thief:    "THIEF",
	Assassin: "ASSASSIN", Hermit: "HERMIT", NightLord: "NIGHTLORD",
	Bandit: "BANDIT", ChiefBandit: "CHIEFBANDIT", Shadower: "SHADOWER",
	Pirate:  "PIRATE",
	Brawler: "BRAWLER", Marauder: "MARAUDER", Buccaneer: "BUCCANEER",
	Gunslinger: "GUNSLINGER", Outlaw: "OUTLAW", Corsair: "CORSAIR",
	MapleLeafBrigadier: "MAPLELEAF_BRIGADIER",
	GM:                 "GM", SuperGM: "SUPERGM",
	Noblesse:     "NOBLESSE",
	DawnWarrior1: "DAWNWARRIOR1", DawnWarrior2: "DAWNWARRIOR2", DawnWarrior3: "DAWNWARRIOR3", DawnWarrior4: "DAWNWARRIOR4",
	BlazeWizard1: "BLAZEWIZARD1", BlazeWizard2: "BLAZEWIZARD2", BlazeWizard3: "BLAZEWIZARD3", BlazeWizard4: "BLAZEWIZARD4",
	WindArcher1: "WINDARCHER1", WindArcher2: "WINDARCHER2", WindArcher3: "WINDARCHER3", WindArcher4: "WINDARCHER4",
	NightWalker1: "NIGHTWALKER1", NightWalker2: "NIGHTWALKER2", NightWalker3: "NIGHTWALKER3", NightWalker4: "NIGHTWALKER4",
	ThunderBreaker1: "THUNDERBREAKER1", ThunderBreaker2: "THUNDERBREAKER2", ThunderBreaker3: "THUNDERBREAKER3", ThunderBreaker4: "THUNDERBREAKER4",
	Legend: "LEGEND", Evan: "EVAN",
	Aran1: "ARAN1", Aran2: "ARAN2", Aran3: "ARAN3", Aran4: "ARAN4",
	Evan1: "EVAN1", Evan2: "EVAN2", Evan3: "EVAN3", Evan4: "EVAN4", Evan5: "EVAN5",
	Evan6: "EVAN6", Evan7: "EVAN7", Evan8: "EVAN8", Evan9: "EVAN9", Evan10: "EVAN10",
}

// String returns the Java enum name, or the number of an unknown job.
func (j Job) String() string {
	if name, ok := jobNames[j]; ok {
		return name
	}
	return strconv.Itoa(int(j))
}

// JobByID returns the job with an id, and whether there is one.
// Port of client/Job.java getById, which gives null for an unknown id.
func JobByID(id int32) (Job, bool) {
	_, ok := jobNames[Job(id)]
	return Job(id), ok
}

// JobBy5ByteEncoding returns the first job a client job bit stands for.
// Port of client/Job.java getBy5ByteEncoding.
func JobBy5ByteEncoding(encoded int32) Job {
	switch encoded {
	case 2:
		return Warrior
	case 4:
		return Magician
	case 8:
		return Bowman
	case 16:
		return Thief
	case 32:
		return Pirate
	case 1024:
		return Noblesse
	case 2048:
		return DawnWarrior1
	case 4096:
		return BlazeWizard1
	case 8192:
		return WindArcher1
	case 16384:
		return NightWalker1
	case 32768:
		return ThunderBreaker1
	default:
		return Beginner
	}
}

// IsA reports whether j is base or an advancement of it. As in Java, Legend and
// Evan (2000 and 2001) each count as the other.
// Port of client/Job.java isA.
func (j Job) IsA(base Job) bool {
	branch := base / 10
	return (j/10 == branch && j >= base) || (branch%10 == 0 && j/100 == base/100)
}

// Niche returns the class family: 0 beginner, 1 warrior, 2 magician, 3 bowman,
// 4 thief, 5 pirate, 8 and 9 staff. Aran is 1 and Evan 2.
// Port of client/Job.java getJobNiche.
func (j Job) Niche() int32 {
	return int32(j/100) % 10
}

// Type returns 0 for explorers, 1 for Cygnus Knights and 2 for Aran and Evan.
// Port of client/Character.java getJobType.
func (j Job) Type() int32 {
	return int32(j / 1000)
}

// The opt values of Job.Style, which only matter to pirates.
const (
	StyleDex byte = 0x40
	StyleStr byte = 0x80
)

// Style returns the explorer job whose fighting style j shares. opt tells a
// Brawler (StyleStr) from a Gunslinger (any other value).
// Port of client/Character.java getJobStyleInternal.
func (j Job) Style(opt byte) Job {
	switch j / 100 {
	case Warrior / 100, DawnWarrior1 / 100, Aran1 / 100:
		return Warrior
	case Magician / 100, BlazeWizard1 / 100, Evan1 / 100:
		return Magician
	case Bowman / 100, WindArcher1 / 100:
		if j/10 == Crossbowman/10 {
			return Crossbowman
		}
		return Bowman
	case Thief / 100, NightWalker1 / 100:
		return Thief
	case Pirate / 100, ThunderBreaker1 / 100:
		if opt == StyleStr {
			return Brawler
		}
		return Gunslinger
	}
	return Beginner
}

// IsCygnus reports whether j is a Cygnus Knight, Noblesse included.
// Port of client/Character.java isCygnus.
func (j Job) IsCygnus() bool {
	return j.Type() == 1
}

// IsAran reports whether j is in 2000..2112. As in Java that takes in Evan (2001);
// GameConstants.isAran does not.
// Port of client/Character.java isAran.
func (j Job) IsAran() bool {
	return j >= Legend && j <= Aran4
}

// IsBeginner reports whether j has no class yet. As in Java, Evan (2001) does not count.
// Port of client/Character.java isBeginnerJob.
func (j Job) IsBeginner() bool {
	return j == Beginner || j == Noblesse || j == Legend
}

// IsGM reports whether j is a staff job. Port of client/Character.java isGmJob.
func (j Job) IsGM() bool {
	n := j.Niche()
	return n >= 8 && n <= 9
}

// Branch returns the advancement: 0 for beginners, 1 for first jobs, then 2 and up.
// As in Java, Evan (2001) is 3 and Evan10 is 10.
// Port of constants/game/GameConstants.java getJobBranch.
func (j Job) Branch() int32 {
	switch {
	case j%1000 == 0:
		return 0
	case j%100 == 0:
		return 1
	default:
		return 2 + int32(j%10)
	}
}

// SkillBook returns which of the ten SP pools j spends from: 1 to 9 for Evan2 to
// Evan10, otherwise 0.
// Port of constants/game/GameConstants.java getSkillBook.
func (j Job) SkillBook() int {
	if j >= Evan2 && j <= Evan10 {
		return int(j) - 2209
	}
	return 0
}

// HasSPTable reports whether j is an Evan, whose SP is kept per skill book.
// Port of constants/game/GameConstants.java hasSPTable.
func (j Job) HasSPTable() bool {
	return j == Evan || j == Evan1 || (j >= Evan2 && j <= Evan10)
}
