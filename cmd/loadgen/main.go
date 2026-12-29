// Command loadgen runs synthetic MapleStory v83 / Voyage protocol clients
// against an in-process Go server stack or a remote login/channel target,
// measuring per-operation latency histograms and throughput.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/loadgen"
)

func main() {
	clients := flag.Int("clients", 10, "number of concurrent synthetic clients")
	rampSec := flag.Float64("ramp", 1.0, "ramp-up duration in seconds across all clients")
	target := flag.String("target", "", "external login server addr host:port (default: boot in-process Go stack)")
	channelAddr := flag.String("channel-addr", "", "optional channel server addr override (default: SERVER_IP from login)")
	clientKey := flag.String("client-key", "", "optional VOYAGEKEY preamble")
	moves := flag.Int("moves", loadgen.DefaultMoves, "number of movement packets per client")
	chats := flag.Int("chats", loadgen.DefaultChats, "number of chat packets per client")
	thinkMin := flag.Duration("think-min", loadgen.DefaultThinkMin, "minimum jittered think-time between actions")
	thinkMax := flag.Duration("think-max", loadgen.DefaultThinkMax, "maximum jittered think-time between actions")
	opTimeout := flag.Duration("timeout", loadgen.DefaultOpTimeout, "per-operation timeout")
	jsonOut := flag.String("json", "", "optional path to write JSON report")
	dsn := flag.String("dsn", "", "MySQL DSN for in-process stack (default: VOYAGE_DB)")
	assetsDir := flag.String("assets", "", "Voyage assets directory for in-process stack (default: ASSETS_PATH)")
	userPrefix := flag.String("user-prefix", "loadgen", "username prefix when dialing an external -target")
	password := flag.String("password", "loadgenpass1", "account password when dialing an external -target")
	seedExternal := flag.Bool("seed-external", false, "seed throwaway accounts/characters in -dsn for an external -target (removed on exit)")
	mapID := flag.Int("map-id", int(loadgen.DefaultMapID), "starting map for seeded external characters")
	flag.Parse()

	if *clients <= 0 {
		fmt.Fprintln(os.Stderr, "loadgen: -clients must be > 0")
		os.Exit(2)
	}
	if *rampSec < 0 {
		fmt.Fprintln(os.Stderr, "loadgen: -ramp must be >= 0")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg := loadgen.Config{
		Clients:     *clients,
		Ramp:        time.Duration(*rampSec * float64(time.Second)),
		LoginAddr:   *target,
		ChannelAddr: *channelAddr,
		ClientKey:   *clientKey,
		Moves:       *moves,
		Chats:       *chats,
		ThinkMin:    *thinkMin,
		ThinkMax:    *thinkMax,
		OpTimeout:   *opTimeout,
	}

	if cfg.LoginAddr == "" {
		stack, err := loadgen.StartInProcessStack(ctx, loadgen.StackConfig{
			DSN:       *dsn,
			AssetsDir: *assetsDir,
			Clients:   *clients,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "loadgen: boot in-process stack: %v\n", err)
			os.Exit(1)
		}
		defer func() {
			if err := stack.Close(); err != nil {
				fmt.Fprintf(os.Stderr, "loadgen: shutdown stack: %v\n", err)
			}
		}()
		cfg.LoginAddr = stack.LoginAddr()
		cfg.ChannelAddr = stack.ChannelAddr()
		cfg.Credentials = stack.Credentials()
	} else if *seedExternal {
		seed, err := loadgen.SeedExternal(ctx, *dsn, *clients, int32(*mapID))
		if err != nil {
			fmt.Fprintf(os.Stderr, "loadgen: seed external accounts: %v\n", err)
			os.Exit(1)
		}
		defer func() {
			if err := seed.Close(); err != nil {
				fmt.Fprintf(os.Stderr, "loadgen: clean seeded accounts: %v\n", err)
			}
		}()
		cfg.Credentials = seed.Credentials()
		cfg.LoginAddr = *target
		if *channelAddr != "" {
			cfg.ChannelAddr = *channelAddr
		}
	} else {
		creds := make([]loadgen.Credentials, *clients)
		for i := range *clients {
			creds[i] = loadgen.Credentials{
				Username: fmt.Sprintf("%s%02d", *userPrefix, i),
				Password: *password,
			}
		}
		cfg.Credentials = creds
	}

	res, err := loadgen.Run(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "loadgen: run failed: %v\n", err)
		os.Exit(1)
	}

	if err := loadgen.WriteText(os.Stdout, res.Summary); err != nil {
		fmt.Fprintf(os.Stderr, "loadgen: write text report: %v\n", err)
		os.Exit(1)
	}
	if *jsonOut != "" {
		if err := loadgen.WriteJSON(*jsonOut, res.Summary); err != nil {
			fmt.Fprintf(os.Stderr, "loadgen: %v\n", err)
			os.Exit(1)
		}
	}
	if len(res.Errors) > 0 {
		fmt.Fprintf(os.Stderr, "\nErrors (%d):\n", len(res.Errors))
		for _, ce := range res.Errors {
			fmt.Fprintf(os.Stderr, "  - %s\n", ce.Error())
		}
		os.Exit(1)
	}
}
