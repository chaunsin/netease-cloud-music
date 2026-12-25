// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chaunsin/netease-cloud-music/config"
	"github.com/chaunsin/netease-cloud-music/pkg/log"
	"github.com/chaunsin/netease-cloud-music/pkg/utils"
)

const (
	title               = "                       _    _\n ___  ___  _____  ___ | |_ | |\n|   ||  _||     ||  _||  _|| |\n|_|_||___||_|_|_||___||_|  |_|\n"
	defaultBuildVersion = "dev"
	unknownBuildValue   = "unknown"
	shortCommitLen      = 7
)

type RootOpts struct {
	Debug  bool   // 是否开启命令行debug模式
	Config string // 配置文件路径
	Home   string
}

type Root struct {
	Cfg  *config.Config
	Opts RootOpts
	cmd  *cobra.Command
	l    log.Logger
}

func New() *Root {
	c := &Root{
		cmd: &cobra.Command{
			Use:   "ncmctl",
			Short: "NetEase Cloud Music command-line toolbox",
			Long: "ncmctl provides NetEase Cloud Music login, scheduled account tasks, media download and upload, " +
				"NCM file decoding, API payload debugging, and an HTTP(S) monitoring proxy.\n" +
				"Run 'ncmctl <command> --help' for command-specific inputs, side effects, and limits.\n\n" +
				"MIT License Copyright (c) 2026 chaunsin\nhttps://github.com/chaunsin/netease-cloud-music\n" + title,
			Example: "  ncmctl login qrcode\n" +
				"  ncmctl download --level lossless 2161154646\n" +
				"  ncmctl ncm input.ncm --output ./decoded\n" +
				"  ncmctl task --sign --scrobble\n" +
				"  ncmctl proxy",
		},
	}
	c.cmd.SetVersionTemplate(`{{printf "%s\n" .Version}}`)
	c.cmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		var (
			cfgPath = c.Opts.Config
			home    = filepath.Clean(utils.Ternary(c.Opts.Home != "", c.Opts.Home, config.HomeDir))
		)
		if c.Opts.Config != "" {
			var err error

			if !utils.FileExists(c.Opts.Config) {
				return fmt.Errorf("config file not exists: %s", c.Opts.Config)
			}

			c.Cfg, err = config.New(c.Opts.Config)
			if err != nil {
				return fmt.Errorf("init config error: %w", err)
			}
		} else {
			cfgPath = "default"
			c.Cfg = config.GetDefault()
		}

		c.Cfg.ReplaceMagicVariables("HOME", home)
		c.Cfg.Network.HomeDir = home

		if err := c.Cfg.Validate(); err != nil {
			return fmt.Errorf("config validate error: %w", err)
		}

		// 命令行开启了debug模式优先级大于配置文件中得优先级
		if c.Opts.Debug {
			c.Cfg.Log.Stdout = true
			c.Cfg.Log.Level = "debug"
			c.Cfg.Network.Debug = true
		}

		if err := c.l.Close(); err != nil {
			return fmt.Errorf("close previous logger: %w", err)
		}

		// Keep the address stable for commands registered before configuration is loaded.
		c.l = *log.New(c.Cfg.Log)
		log.SetDefault(&c.l)
		c.l.Debugf("[config] init home=%s path=%s log=%+v network=%+v", home, cfgPath, c.Cfg.Log, c.Cfg.Network)
		return nil
	}
	c.addFlags()

	// add sub commands
	c.Add(NewCrypto(c, &c.l).Command())
	c.Add(NewLogin(c, &c.l).Command())
	c.Add(NewLogout(c, &c.l).Command())
	c.Add(NewPartner(c, &c.l).Command())
	c.Add(NewCurl(c, &c.l).Command())
	c.Add(NewProxy(c).Command())
	c.Add(NewCloud(c, &c.l).Command())
	c.Add(NewTask(c, &c.l).Command())
	c.Add(NewDailySongShare(c, &c.l).Command())
	c.Add(NewFansGroup(c, &c.l).Command())
	c.Add(NewScrobble(c, &c.l).Command())
	c.Add(NewSignIn(c, &c.l).Command())
	c.Add(NewYunBei(c, &c.l).Command())
	c.Add(NewNCM(c, &c.l).Command())
	c.Add(NewDownload(c, &c.l).Command())
	c.Add(NewUpdate(c).Command())
	return c
}

func (c *Root) Version(version, buildTime, commitHash string) {
	info, _ := debug.ReadBuildInfo()
	version, buildTime, commitHash = resolveBuildInfo(version, buildTime, commitHash, info)
	c.cmd.Version = fmt.Sprintf("%s\n Version: \t%s\n Go version: \t%s\n Git commit: \t%s\n OS/Arch: \t%s\n Build time: \t%s",
		title, version, runtime.Version(), commitHash, runtime.GOOS+"/"+runtime.GOARCH, buildTime)
}

func (c *Root) Add(command ...*cobra.Command) {
	c.cmd.AddCommand(command...)
}

func (c *Root) Execute() {
	err := c.cmd.Execute()
	if cleanupErr := c.l.Close(); cleanupErr != nil {
		err = errors.Join(err, fmt.Errorf("cleanup: %w", cleanupErr))
	}

	if err != nil {
		c.cmd.PrintErrln(err)
		os.Exit(1)
	}
}

func (c *Root) addFlags() {
	c.cmd.PersistentFlags().BoolVar(
		&c.Opts.Debug,
		"debug",
		false,
		"enable verbose logs; API headers and bodies may contain sensitive data",
	)
	c.cmd.PersistentFlags().StringVarP(
		&c.Opts.Config,
		"config",
		"c",
		"",
		"path to a complete YAML configuration file (not auto-discovered)",
	)
	c.cmd.PersistentFlags().StringVar(
		&c.Opts.Home,
		"home",
		config.HomeDir,
		"OS home used for .ncmctl state and substituted for ${HOME} in configured runtime paths",
	)
}

func resolveBuildInfo(version, buildTime, commitHash string, info *debug.BuildInfo) (string, string, string) {
	version = strings.TrimSpace(version)
	buildTime = strings.TrimSpace(buildTime)
	commitHash = strings.TrimSpace(commitHash)

	var mainVer, vcsRev, vcsTime string

	if info != nil && (version == "" || buildTime == "" || commitHash == "") {
		if v := strings.TrimSpace(info.Main.Version); v != "(devel)" {
			mainVer = v
		}

		var vcsModified bool

		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				vcsRev = strings.TrimSpace(setting.Value)
			case "vcs.time":
				vcsTime = strings.TrimSpace(setting.Value)
			case "vcs.modified":
				vcsModified = setting.Value == "true"
			}
		}

		if vcsRev != "" {
			vcsRev = vcsRev[:min(len(vcsRev), shortCommitLen)]
			if vcsModified {
				vcsRev += "-dirty"
			}
		}
	}

	return cmp.Or(version, mainVer, defaultBuildVersion),
		cmp.Or(buildTime, vcsTime, unknownBuildValue),
		cmp.Or(commitHash, vcsRev, unknownBuildValue)
}
