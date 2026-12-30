package chat

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	// UserCommandPrefix starts player commands (@command).
	// Ported from client/command/CommandsExecutor.java:USER_HEADING.
	UserCommandPrefix = '@'
	// GMCommandPrefix starts GM commands (!command).
	// Ported from client/command/CommandsExecutor.java:GM_HEADING.
	GMCommandPrefix = '!'

	// DefaultMaxAP is the default MAX_AP cap from config.yaml (server.MAX_AP).
	DefaultMaxAP = 32767
	// DefaultItemLimitOnMap is the default ITEM_LIMIT_ON_MAP from config.yaml.
	DefaultItemLimitOnMap = 200

	// StewardNPCID is the NPC opened by @help / @commands (constants/id/NpcId.java:STEWARD).
	StewardNPCID int32 = 9201143
	// HeracleNPCID is the NPC opened by @credits (constants/id/NpcId.java:HERACLE).
	HeracleNPCID int32 = 2010007
)

// StatKind selects which primary stat @str/@dex/@int/@luk distributes AP into.
type StatKind int

const (
	StatStr StatKind = iota
	StatDex
	StatInt
	StatLuk
)

// IsCommand reports whether content is a command for a character with gmLevel.
// Regular players use '@'; GMs (gmLevel > 1) may use '@' or '!'.
//
// Ported from client/command/CommandsExecutor.java:isCommand.
func IsCommand(gmLevel int, content string) bool {
	if content == "" {
		return false
	}
	heading := content[0]
	if IsGM(gmLevel) {
		return heading == UserCommandPrefix || heading == GMCommandPrefix
	}
	return heading == UserCommandPrefix
}

// ParsedCommand is the parsed representation of a @command / !command chat line.
type ParsedCommand struct {
	Heading byte
	Name    string   // Lowercased command name without heading
	RawArgs string   // Case-preserving argument substring after the first space
	Args    []string // Lowercased space-delimited argument tokens
}

// ParseCommand parses a command line starting with '@' or '!' identically to
// CommandsExecutor.java:handleInternal.
func ParseCommand(message string) (ParsedCommand, bool) {
	if len(message) < 2 {
		return ParsedCommand{}, false
	}
	heading := message[0]
	if heading != UserCommandPrefix && heading != GMCommandPrefix {
		return ParsedCommand{}, false
	}

	body := message[1:]
	namePart, rawArgs, hasSpace := strings.Cut(body, " ")
	if namePart == "" {
		return ParsedCommand{}, false
	}

	var args []string
	if hasSpace {
		lower := strings.ToLower(rawArgs)
		split := strings.Split(lower, " ")
		if len(split) > 0 && split[0] != "" {
			args = split
		}
	}
	if args == nil {
		args = []string{}
	}

	return ParsedCommand{
		Heading: heading,
		Name:    strings.ToLower(namePart),
		RawArgs: rawArgs,
		Args:    args,
	}, true
}

// JoinArgs joins args starting at index start with single spaces.
// Ported from client/command/Command.java:joinStringFrom.
func JoinArgs(args []string, start int) string {
	if start < 0 {
		start = 0
	}
	if start >= len(args) {
		return ""
	}
	return strings.Join(args[start:], " ")
}

// CommandStatus reports the outcome of Dispatcher.Execute.
type CommandStatus int

const (
	CommandExecuted CommandStatus = iota
	CommandNotACommand
	CommandBusy
	CommandInJail
	CommandUnknown
	CommandForbidden
)

// RateInfo supplies character and world rates for @rates and @showrates.
type RateInfo struct {
	WorldExpRate      int
	WorldMesoRate     int
	WorldDropRate     int
	WorldBossDropRate int
	WorldQuestRate    int
	WorldTravelRate   int
	UseQuestRate      bool

	RawExpRate     int
	RawMesoRate    int
	RawDropRate    int
	CouponExpRate  int
	CouponMesoRate int
	CouponDropRate int

	EffectiveExpRate      int
	EffectiveMesoRate     int
	EffectiveDropRate     int
	EffectiveBossDropRate int
	HasNoviceExpRate      bool
}

// OnlinePlayer describes one online character for @online.
type OnlinePlayer struct {
	Name    string
	GMLevel int
	MapName string
}

// OnlineChannel groups online players by 1-based channel ID for @online.
type OnlineChannel struct {
	ChannelID int
	Players   []OnlinePlayer
}

// StatAccessor provides stat queries and AP assignment for @str/@dex/@int/@luk.
type StatAccessor interface {
	RemainingAP() int
	StatValue(kind StatKind) int
	AssignStat(kind StatKind, amount int) bool
}

// CommandPlayer is the character/client surface exposed to command handlers.
type CommandPlayer interface {
	Name() string
	GMLevel() int
	MapID() int32
	SetLastCommandMessage(msg string)
	SendPacket(w *packet.Writer)
}

// Optional capability interfaces for commands needing live game/server state.
// Commands check whether the hook is wired and degrade cleanly when nil.

// ClientLocker mirrors Client.tryacquireClient / releaseClient.
type ClientLocker interface {
	TryAcquire() bool
	Release()
}

// NPCOpener opens an NPC script (e.g. @help -> Steward/"commands", @credits -> Heracle/"credits").
type NPCOpener interface {
	OpenNPC(npcID int32, script string) bool
}

// ScriptDisposer disposes active NPC/quest scripts for @dispose.
type ScriptDisposer interface {
	DisposeScripts()
}

// ExpToggler toggles experience gain for @toggleexp.
type ExpToggler interface {
	ToggleExpGain()
}

// PointsProvider returns RewardPoints and VotePoints for @points.
type PointsProvider interface {
	RewardPoints() int
	VotePoints() int
}

// RatesProvider supplies world and character rates for @rates / @showrates.
type RatesProvider interface {
	Rates() RateInfo
}

// DropLimitProvider returns the current map's dropped item count and configured limit for @droplimit.
type DropLimitProvider interface {
	MapDropCount() int
	MapItemLimit() int
}

// OnlineProvider lists channels and their online characters for @online.
type OnlineProvider interface {
	OnlineChannels() []OnlineChannel
}

// GameCommandStub handles gm0 commands that depend on full game/world subsystems
// not yet wired into the chat package (@gacha, @ranks, @bosshp, @mobhp, etc.).
type GameCommandStub interface {
	HandleGameCommand(name string, ctx *CommandContext, args []string) bool
}

// CommandContext bundles the invoking player and optional server/game capabilities
// passed to every command execution.
type CommandContext struct {
	Player        CommandPlayer
	Lock          ClientLocker
	NPCs          NPCOpener
	Disposer      ScriptDisposer
	ExpToggle     ExpToggler
	Stats         StatAccessor
	Points        PointsProvider
	Rates         RatesProvider
	Drops         DropLimitProvider
	Online        OnlineProvider
	GameStub      GameCommandStub
	MaxAP         int
	ServerStarted time.Time
	Now           func() time.Time
}

func (c *CommandContext) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *CommandContext) maxAP() int {
	if c.MaxAP > 0 {
		return c.MaxAP
	}
	return DefaultMaxAP
}

// YellowMessage sends a yellow tip packet to the player (Character.yellowMessage).
func (c *CommandContext) YellowMessage(msg string) {
	c.Player.SendPacket(YellowTip(msg))
}

// DropMessage sends a server notice packet to the player (Character.dropMessage).
func (c *CommandContext) DropMessage(noticeType NoticeType, msg string) {
	c.Player.SendPacket(ServerNotice(noticeType, msg))
}

// Message sends a pink-text notice (Character.message == dropMessage(5, msg)).
func (c *CommandContext) Message(msg string) {
	c.DropMessage(NoticePinkText, msg)
}

// ShowHint sends a popup hint packet (Character.showHint).
func (c *CommandContext) ShowHint(msg string, width int) {
	c.Player.SendPacket(Hint(msg, width, 0))
}

// CommandFunc executes a registered command.
type CommandFunc func(ctx *CommandContext, args []string)

// CommandInfo describes a registered command for listing and @help output.
type CommandInfo struct {
	Name        string
	Rank        int
	Description string
}

type registeredCommand struct {
	info CommandInfo
	fn   CommandFunc
}

// Dispatcher parses and dispatches @ and ! commands.
// Ported from client/command/CommandsExecutor.java.
type Dispatcher struct {
	commands map[string]registeredCommand
	ordered  []CommandInfo
}

// NewDispatcher creates an empty command Dispatcher.
func NewDispatcher() *Dispatcher {
	return &Dispatcher{
		commands: make(map[string]registeredCommand),
	}
}

// NewDefaultDispatcher creates a Dispatcher pre-populated with all gm0 player
// commands from CommandsExecutor.java:registerLv0Commands.
func NewDefaultDispatcher() *Dispatcher {
	d := NewDispatcher()
	d.RegisterDefaultGM0Commands()
	return d
}

// Register adds a command under one or more case-insensitive aliases.
// Duplicate names are ignored, matching CommandsExecutor.java:addCommand.
func (d *Dispatcher) Register(rank int, description string, fn CommandFunc, names ...string) {
	for _, raw := range names {
		name := strings.ToLower(raw)
		if name == "" {
			continue
		}
		if _, exists := d.commands[name]; exists {
			continue
		}
		info := CommandInfo{
			Name:        name,
			Rank:        rank,
			Description: description,
		}
		d.commands[name] = registeredCommand{info: info, fn: fn}
		d.ordered = append(d.ordered, info)
	}
}

// Lookup looks up a registered command by name (case-insensitive).
func (d *Dispatcher) Lookup(name string) (CommandInfo, bool) {
	cmd, ok := d.commands[strings.ToLower(name)]
	if !ok {
		return CommandInfo{}, false
	}
	return cmd.info, true
}

// Commands returns all registered commands with Rank <= maxRank in registration order.
func (d *Dispatcher) Commands(maxRank int) []CommandInfo {
	out := make([]CommandInfo, 0, len(d.ordered))
	for _, info := range d.ordered {
		if info.Rank <= maxRank {
			out = append(out, info)
		}
	}
	return out
}

// Execute parses and executes a command message on behalf of ctx.Player.
// Ported from client/command/CommandsExecutor.java:handle and handleInternal.
func (d *Dispatcher) Execute(ctx *CommandContext, message string) CommandStatus {
	if ctx == nil || ctx.Player == nil {
		return CommandNotACommand
	}
	if !IsCommand(ctx.Player.GMLevel(), message) {
		return CommandNotACommand
	}

	if ctx.Lock != nil {
		if !ctx.Lock.TryAcquire() {
			ctx.DropMessage(NoticePinkText, "Try again in a while... Latest commands are currently being processed.")
			return CommandBusy
		}
		defer ctx.Lock.Release()
	}

	if ctx.Player.MapID() == JailMapID {
		ctx.YellowMessage("You do not have permission to use commands while in jail.")
		return CommandInJail
	}

	parsed, ok := ParseCommand(message)
	if !ok {
		ctx.YellowMessage("Command '' is not available. See @commands for a list of available commands.")
		return CommandUnknown
	}

	ctx.Player.SetLastCommandMessage(parsed.RawArgs)

	cmd, exists := d.commands[parsed.Name]
	if !exists {
		ctx.YellowMessage("Command '" + parsed.Name + "' is not available. See @commands for a list of available commands.")
		return CommandUnknown
	}
	if ctx.Player.GMLevel() < cmd.info.Rank {
		ctx.YellowMessage("You do not have permission to use this command.")
		return CommandForbidden
	}

	cmd.fn(ctx, parsed.Args)
	return CommandExecuted
}

// RegisterDefaultGM0Commands registers all rank-0 player commands from
// client/command/CommandsExecutor.java:registerLv0Commands.
func (d *Dispatcher) RegisterDefaultGM0Commands() {
	// Pure-logic and cleanly interfaced gm0 commands (16 commands).
	d.Register(0, "Show available commands.", d.cmdHelp, "help", "commands")
	d.Register(0, "Check drop limit of current map.", cmdDropLimit, "droplimit")
	d.Register(0, "Check the GM level of the current character.", cmdCheckGM, "checkgm")
	d.Register(0, "Show current server time.", cmdTime, "time")
	d.Register(0, "Show credits. These people made the server possible.", cmdCredits, "credits")
	d.Register(0, "Show server online time.", cmdUptime, "uptime")
	d.Register(0, "Dispose to fix NPC chat.", cmdDispose, "dispose")
	d.Register(0, "Show all world/character rates.", cmdShowRates, "showrates")
	d.Register(0, "Show your rates.", cmdRates, "rates")
	d.Register(0, "Show all online players.", cmdOnline, "online")
	d.Register(0, "Show point total.", cmdPoints, "points")
	d.Register(0, "Assign AP into STR.", makeStatCommand(StatStr), "str")
	d.Register(0, "Assign AP into DEX.", makeStatCommand(StatDex), "dex")
	d.Register(0, "Assign AP into INT.", makeStatCommand(StatInt), "int")
	d.Register(0, "Assign AP into LUK.", makeStatCommand(StatLuk), "luk")
	d.Register(0, "Toggle enable/disable all exp gain.", cmdToggleExp, "toggleexp")

	// Commands requiring live game/world subsystems: registered with interface stubs.
	d.Register(0, "Show Gachapon items.", makeGameStubCommand("gacha"), "gacha")
	d.Register(0, "Change chat language.", makeGameStubCommand("changel"), "changel")
	d.Register(0, "Show levels of all equipped items.", makeGameStubCommand("equiplv"), "equiplv")
	d.Register(0, "Send a message to online GMs.", makeGameStubCommand("gm"), "gm")
	d.Register(0, "Report a bug.", makeGameStubCommand("reportbug"), "reportbug")
	d.Register(0, "Join an active event.", makeGameStubCommand("joinevent"), "joinevent")
	d.Register(0, "Leave an active event.", makeGameStubCommand("leaveevent"), "leaveevent")
	d.Register(0, "Show server rankings.", makeGameStubCommand("ranks"), "ranks")
	d.Register(0, "Enable PIC code by resetting the cooldown.", makeGameStubCommand("enableauth"), "enableauth")
	d.Register(0, "Claim map ownership.", makeGameStubCommand("mylawn"), "mylawn")
	d.Register(0, "Show boss HP on the current map.", makeGameStubCommand("bosshp"), "bosshp")
	d.Register(0, "Show monster HP on the current map.", makeGameStubCommand("mobhp"), "mobhp")
}

// cmdHelp ports client/command/commands/gm0/HelpCommand.java.
func (d *Dispatcher) cmdHelp(ctx *CommandContext, _ []string) {
	if ctx.NPCs != nil && ctx.NPCs.OpenNPC(StewardNPCID, "commands") {
		return
	}
	cmds := d.Commands(ctx.Player.GMLevel())
	names := make([]string, 0, len(cmds))
	for _, c := range cmds {
		names = append(names, "@"+c.Name)
	}
	ctx.YellowMessage("Available commands: " + strings.Join(names, ", "))
}

// cmdCheckGM ports client/command/commands/gm0/CheckGmCommand.java.
func cmdCheckGM(ctx *CommandContext, _ []string) {
	ctx.YellowMessage(fmt.Sprintf("GM level: %d", ctx.Player.GMLevel()))
}

// cmdTime ports client/command/commands/gm0/TimeCommand.java.
func cmdTime(ctx *CommandContext, _ []string) {
	ctx.YellowMessage("Voyage-Server Time: " + ctx.now().Format("15:04:05"))
}

// cmdUptime ports client/command/commands/gm0/UptimeCommand.java.
func cmdUptime(ctx *CommandContext, _ []string) {
	elapsed := max(ctx.now().Sub(ctx.ServerStarted), 0)
	totalSec := int64(elapsed / time.Second)
	seconds := totalSec % 60
	minutes := (totalSec / 60) % 60
	hours := (totalSec / 3600) % 24
	days := totalSec / 86400
	ctx.YellowMessage(fmt.Sprintf(
		"Server has been online for %d days %d hours %d minutes and %d seconds.",
		days, hours, minutes, seconds,
	))
}

// cmdCredits ports client/command/commands/gm0/StaffCommand.java.
func cmdCredits(ctx *CommandContext, _ []string) {
	if ctx.NPCs != nil && ctx.NPCs.OpenNPC(HeracleNPCID, "credits") {
		return
	}
	ctx.YellowMessage("Credits are not available right now.")
}

// cmdDispose ports client/command/commands/gm0/DisposeCommand.java.
func cmdDispose(ctx *CommandContext, _ []string) {
	if ctx.Disposer != nil {
		ctx.Disposer.DisposeScripts()
	}
	ctx.Player.SendPacket(EnableActions())
	ctx.Message("You've been disposed.")
}

// cmdToggleExp ports client/command/commands/gm0/ToggleExpCommand.java.
func cmdToggleExp(ctx *CommandContext, _ []string) {
	if ctx.ExpToggle != nil {
		ctx.ExpToggle.ToggleExpGain()
	}
}

// cmdPoints ports client/command/commands/gm0/ReadPointsCommand.java.
func cmdPoints(ctx *CommandContext, params []string) {
	if len(params) > 2 {
		ctx.YellowMessage("Syntax: @points (rp|vp|all)")
		return
	}
	var rp, vp int
	if ctx.Points != nil {
		rp = ctx.Points.RewardPoints()
		vp = ctx.Points.VotePoints()
	}
	if len(params) == 0 {
		ctx.YellowMessage(fmt.Sprintf("RewardPoints: %d | VotePoints: %d", rp, vp))
		return
	}
	switch params[0] {
	case "rp":
		ctx.YellowMessage(fmt.Sprintf("RewardPoints: %d", rp))
	case "vp":
		ctx.YellowMessage(fmt.Sprintf("VotePoints: %d", vp))
	default:
		ctx.YellowMessage(fmt.Sprintf("RewardPoints: %d | VotePoints: %d", rp, vp))
	}
}

// makeStatCommand ports StatStrCommand, StatDexCommand, StatIntCommand, and StatLukCommand.
func makeStatCommand(kind StatKind) CommandFunc {
	return func(ctx *CommandContext, params []string) {
		if ctx.Stats == nil {
			ctx.DropMessage(NoticeBlue, fmt.Sprintf("Please make sure your AP is not over %d and you have enough to distribute.", ctx.maxAP()))
			return
		}
		remainingAP := ctx.Stats.RemainingAP()
		var amount int
		if len(params) > 0 {
			parsed, err := strconv.Atoi(params[0])
			if err != nil {
				ctx.DropMessage(NoticeBlue, "That is not a valid number!")
				return
			}
			amount = min(parsed, remainingAP)
		} else {
			amount = min(remainingAP, ctx.maxAP()-ctx.Stats.StatValue(kind))
		}
		if !ctx.Stats.AssignStat(kind, max(amount, 0)) {
			ctx.DropMessage(NoticeBlue, fmt.Sprintf("Please make sure your AP is not over %d and you have enough to distribute.", ctx.maxAP()))
		}
	}
}

// cmdRates ports client/command/commands/gm0/RatesCommand.java.
func cmdRates(ctx *CommandContext, _ []string) {
	var r RateInfo
	if ctx.Rates != nil {
		r = ctx.Rates.Rates()
	}
	var sb strings.Builder
	sb.WriteString("#eCHARACTER RATES#n\r\n\r\n")
	fmt.Fprintf(&sb, "EXP Rate: #e#b%dx#k#n", r.EffectiveExpRate)
	if r.HasNoviceExpRate {
		sb.WriteString(" - novice rate")
	}
	sb.WriteString("\r\n")
	fmt.Fprintf(&sb, "MESO Rate: #e#b%dx#k#n\r\n", r.EffectiveMesoRate)
	fmt.Fprintf(&sb, "DROP Rate: #e#b%dx#k#n\r\n", r.EffectiveDropRate)
	fmt.Fprintf(&sb, "BOSS DROP Rate: #e#b%dx#k#n\r\n", r.EffectiveBossDropRate)
	if r.UseQuestRate {
		fmt.Fprintf(&sb, "QUEST Rate: #e#b%dx#k#n\r\n", r.WorldQuestRate)
	}
	ctx.ShowHint(sb.String(), 300)
}

// cmdShowRates ports client/command/commands/gm0/ShowRatesCommand.java.
func cmdShowRates(ctx *CommandContext, _ []string) {
	var r RateInfo
	if ctx.Rates != nil {
		r = ctx.Rates.Rates()
	}
	var sb strings.Builder
	sb.WriteString("#eEXP RATE#n\r\n")
	fmt.Fprintf(&sb, "World EXP Rate: #k%dx#k\r\n", r.WorldExpRate)
	fmt.Fprintf(&sb, "Player EXP Rate: #k%dx#k\r\n", r.RawExpRate)
	if r.CouponExpRate != 1 && r.CouponExpRate != 0 {
		fmt.Fprintf(&sb, "Coupon EXP Rate: #k%dx#k\r\n", r.CouponExpRate)
	}
	fmt.Fprintf(&sb, "EXP Rate: #e#b%dx#k#n", r.EffectiveExpRate)
	if r.HasNoviceExpRate {
		sb.WriteString(" - novice rate")
	}
	sb.WriteString("\r\n")

	sb.WriteString("\r\n#eMESO RATE#n\r\n")
	fmt.Fprintf(&sb, "World MESO Rate: #k%dx#k\r\n", r.WorldMesoRate)
	fmt.Fprintf(&sb, "Player MESO Rate: #k%dx#k\r\n", r.RawMesoRate)
	if r.CouponMesoRate != 1 && r.CouponMesoRate != 0 {
		fmt.Fprintf(&sb, "Coupon MESO Rate: #k%dx#k\r\n", r.CouponMesoRate)
	}
	fmt.Fprintf(&sb, "MESO Rate: #e#b%dx#k#n\r\n", r.EffectiveMesoRate)

	sb.WriteString("\r\n#eDROP RATE#n\r\n")
	fmt.Fprintf(&sb, "World DROP Rate: #k%dx#k\r\n", r.WorldDropRate)
	fmt.Fprintf(&sb, "Player DROP Rate: #k%dx#k\r\n", r.RawDropRate)
	if r.CouponDropRate != 1 && r.CouponDropRate != 0 {
		fmt.Fprintf(&sb, "Coupon DROP Rate: #k%dx#k\r\n", r.CouponDropRate)
	}
	fmt.Fprintf(&sb, "DROP Rate: #e#b%dx#k#n\r\n", r.EffectiveDropRate)

	sb.WriteString("\r\n#eBOSS DROP RATE#n\r\n")
	fmt.Fprintf(&sb, "World BOSS DROP Rate: #k%dx#k\r\n", r.WorldBossDropRate)
	fmt.Fprintf(&sb, "Player DROP Rate: #k%dx#k\r\n", r.RawDropRate)
	if r.CouponDropRate != 1 && r.CouponDropRate != 0 {
		fmt.Fprintf(&sb, "Coupon DROP Rate: #k%dx#k\r\n", r.CouponDropRate)
	}
	fmt.Fprintf(&sb, "BOSS DROP Rate: #e#b%dx#k#n\r\n", r.EffectiveBossDropRate)

	if r.UseQuestRate {
		sb.WriteString("\r\n#eQUEST RATE#n\r\n")
		fmt.Fprintf(&sb, "World QUEST Rate: #e#b%dx#k#n\r\n", r.WorldQuestRate)
	}

	sb.WriteString("\r\n")
	fmt.Fprintf(&sb, "World TRAVEL Rate: #e#b%dx#k#n\r\n", r.WorldTravelRate)
	ctx.ShowHint(sb.String(), 300)
}

// cmdDropLimit ports client/command/commands/gm0/DropLimitCommand.java.
func cmdDropLimit(ctx *CommandContext, _ []string) {
	dropCount := 0
	limit := DefaultItemLimitOnMap
	if ctx.Drops != nil {
		dropCount = ctx.Drops.MapDropCount()
		if l := ctx.Drops.MapItemLimit(); l > 0 {
			limit = l
		}
	}
	color := "#b"
	if float32(dropCount)/float32(limit) >= 0.75 {
		color = "#r"
	}
	ctx.ShowHint(fmt.Sprintf("Current drop count: %s%d#k / #e%d#n", color, dropCount, limit), 300)
}

// cmdOnline ports client/command/commands/gm0/OnlineCommand.java.
func cmdOnline(ctx *CommandContext, _ []string) {
	if ctx.Online == nil {
		return
	}
	for _, ch := range ctx.Online.OnlineChannels() {
		ctx.YellowMessage(fmt.Sprintf("Players in Channel %d:", ch.ChannelID))
		for _, p := range ch.Players {
			if !IsGM(p.GMLevel) {
				ctx.Message(" >> " + MakeMapleReadable(p.Name) + " is at " + p.MapName + ".")
			}
		}
	}
}

func makeGameStubCommand(name string) CommandFunc {
	return func(ctx *CommandContext, args []string) {
		if ctx.GameStub != nil && ctx.GameStub.HandleGameCommand(name, ctx, args) {
			return
		}
		ctx.YellowMessage("Command '" + name + "' is not available yet.")
	}
}
