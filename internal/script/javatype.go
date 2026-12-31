package script

import (
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/dop251/goja"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// jobRef is the parameter of methods that take a Job. Using null fails, as in Java.
type jobRef struct{ *character.Job }

// constant makes each job one object in a Runtime, as an enum constant is.
func (j jobRef) constant() string { return "client.Job." + j.String() }

func jobHandle(id int32) handle {
	job := character.Job(id)
	return handle{jobRef{&job}, methods{
		"getId":       {func() int32 { return id }},
		"getJobNiche": {job.Niche},
	}}
}

// javaUse matches what scripts do with the global Java. The class is empty for anything
// but Java.type with a literal.
var javaUse = regexp.MustCompile(`\bJava\.\w+(?:\(\s*['"]([^'"]+)['"]\s*\))?`)

// javaClass is a Java class as Java.type gives it: its static methods and fields, and its
// constructors if scripts make objects of it.
type javaClass struct {
	construct []any // each returns a handle
	statics   methods
	instance  methods // of getInstance, for a service
}

// service is a class of which scripts use the one object that getInstance returns.
func service(instance methods) javaClass {
	return javaClass{
		statics:  methods{"getInstance": {func() methods { return instance }}},
		instance: instance,
	}
}

// javaEnv is what the classes can ask about the server. m is nil for a Runtime that has no
// Manager, and c is nil except in QuestGaps, which asks what a player's scripts could not do.
type javaEnv struct {
	m *Manager
	c *Client
}

func (e javaEnv) settings() Settings {
	if e.m == nil {
		return defaultSettings()
	}
	return e.m.Settings
}

// quests is the server's data, which may know more than QuestData asks for.
func (e javaEnv) quests() any {
	if e.m == nil {
		return nil
	}
	return e.m.quests
}

// static returns the overloads, or the stub of a method that is not ported.
func static(ported bool, overloads ...any) []any {
	if !ported {
		return notPortedOverloads
	}
	return overloads
}

// forPlayer is false only if QuestGaps asks for a player that is no T.
func forPlayer[T any](e javaEnv) bool {
	if e.c == nil {
		return true
	}
	_, ok := e.c.Player.(T)
	return ok
}

// javaClasses are the classes that scripts can look up.
var javaClasses = map[string]func(javaEnv) javaClass{
	"client.BuffStat":                                   buffStatClass,
	"client.Character":                                  characterClass,
	"client.PartyQuestRecord":                           partyQuestRecordClass,
	"client.Job":                                        jobClass,
	"client.command.CommandsExecutor":                   commandsClass,
	"client.inventory.InventoryType":                    inventoryTypeClass,
	"client.inventory.Item":                             itemClass,
	"client.inventory.manipulator.InventoryManipulator": manipulatorClass,
	"config.YamlConfig":                                 yamlConfigClass,
	"constants.game.ExpTable":                           expTableClass,
	"constants.game.GameConstants":                      func(javaEnv) javaClass { return javaClass{statics: gameConstants} },
	"constants.id.MapId":                                mapIDClass,
	"java.awt.Point":                                    pointClass,
	"java.awt.Rectangle":                                rectangleClass,
	"net.server.Server":                                 serverClass,
	"net.server.channel.Channel":                        channelClass,
	"net.server.channel.handlers.RingActionHandler":     ringClass,
	"net.server.guild.Guild":                            guildClass,
	// The class of an array, which only Java.to takes.
	"net.server.world.PartyCharacter[]":    func(javaEnv) javaClass { return javaClass{} },
	"java.util.ArrayList":                  arrayListClass,
	"server.life.BalrogFight":              balrogFightClass,
	"server.ItemInformationProvider":       itemInformationClass,
	"server.ShopFactory":                   shopFactoryClass,
	"server.expeditions.ExpeditionType":    expeditionTypeClass,
	"server.expeditions.ExpeditionBossLog": expeditionBossLogClass,
	"server.partyquest.Pyramid":            pyramidClass,
	"java.time.LocalDate":                  localDateClass,
	"server.gachapon.Gachapon":             gachaponClass,
	"server.life.LifeFactory":              lifeFactoryClass,
	"server.life.PinkBeanFight":            pinkBeanFightClass,
	"server.life.PlayerNPC":                playerNPCClass,
	"tools.PacketCreator":                  packetCreatorClass,
	"tools.packets.WeddingPackets":         weddingPacketsClass,
}

// installJava defines the globals of GraalJS that scripts reach Java with: Java.type, Java.to
// and the package java. A class is the same object each time it is looked up.
func installJava(vm *goja.Runtime, env javaEnv) error {
	found := map[string]goja.Value{}
	lookUp := func(name string) goja.Value {
		if class, ok := found[name]; ok {
			return class
		}
		build, ok := javaClasses[name]
		if !ok {
			panic(vm.NewGoError(fmt.Errorf("Java.type('%s') is not ported yet", name)))
		}
		class := build(env).value(vm)
		found[name] = class
		return class
	}
	java := vm.NewObject()
	if err := java.Set("type", func(name string) goja.Value { return lookUp(name) }); err != nil {
		return err
	}
	// Java.to makes a Java array of a JavaScript one. Scripts return it to Go, which takes
	// the JavaScript array as it is.
	if err := java.Set("to", func(array, _ goja.Value) goja.Value { return array }); err != nil {
		return err
	}
	// Java.from makes a JavaScript array of a Java one, which toArray() has made already.
	if err := java.Set("from", func(array goja.Value) goja.Value { return array }); err != nil {
		return err
	}
	if err := vm.Set("Java", java); err != nil {
		return err
	}
	awt := vm.NewObject()
	for _, name := range []string{"Point", "Rectangle"} {
		getter := vm.ToValue(func(goja.FunctionCall) goja.Value { return lookUp("java.awt." + name) })
		if err := awt.DefineAccessorProperty(name, getter, nil, goja.FLAG_FALSE, goja.FLAG_TRUE); err != nil {
			return err
		}
	}
	pkg := vm.NewObject()
	if err := pkg.Set("awt", awt); err != nil {
		return err
	}
	return vm.Set("java", pkg)
}

// value is the class in a Runtime: a constructor if it has any, else a plain object.
func (c javaClass) value(vm *goja.Runtime) goja.Value {
	if c.construct == nil {
		return bind(vm, c.statics)
	}
	object := vm.ToValue(func(call goja.ConstructorCall) *goja.Object {
		for _, overload := range c.construct {
			fn := reflect.ValueOf(overload)
			if args, ok := convertArgs(vm, fn.Type(), call.Arguments); ok {
				return callHost(vm, "new", fn, args).ToObject(vm)
			}
		}
		panic(vm.NewTypeError("new: no overload takes the arguments %v", call.Arguments))
	}).ToObject(vm)
	bindTo(vm, object, c.statics)
	return object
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
