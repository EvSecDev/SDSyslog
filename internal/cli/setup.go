package cli

import (
	"flag"
	"fmt"
	"os"
	"sdsyslog/internal/global"
	"sdsyslog/internal/heartbeats"
	"sdsyslog/internal/setup"
)

// Setup/installation options
func SetupMode(cliOpts *CommandSet, commandname string, args []string) {
	var newKeyPair bool
	var newSigningKeys bool
	var newSendConf bool
	var newRecvConf bool
	var installSender bool
	var installReceiver bool
	var uninstallSender bool
	var uninstallReceiver bool
	var removeHeartbeatHost string
	var confPath string
	var dryRun bool
	var verbose bool

	commandFlags := flag.NewFlagSet(commandname, flag.ExitOnError)
	commandFlags.BoolVar(&uninstallSender, "uninstall-sender", false, "Remove the sender daemon")
	commandFlags.BoolVar(&uninstallReceiver, "uninstall-receiver", false, "Remove the receiver daemon")
	commandFlags.BoolVar(&installSender, "install-sender", false, "Install/Upgrade the sender daemon")
	commandFlags.BoolVar(&installReceiver, "install-receiver", false, "Install/Upgrade the receiver daemon")
	commandFlags.StringVar(&confPath, "c", "", "Path to config file")
	commandFlags.StringVar(&confPath, "config", "", "Path to config file")
	commandFlags.BoolVar(&newKeyPair, "create-keys", false, "Create new persistent key pair (prints to stdout)")
	commandFlags.BoolVar(&newSigningKeys, "create-signing-keys", false, "Create new persistent signing key pair (prints to stdout)")
	commandFlags.BoolVar(&newSendConf, "send-config-template", false, "Create new template config for the sender daemon (using config path arg)")
	commandFlags.BoolVar(&newRecvConf, "recv-config-template", false, "Create new template config for the receiver daemon (using config path arg)")
	commandFlags.StringVar(&removeHeartbeatHost, "remove-heartbeat-host", "", "Remove heartbeat status from given hostname (requires config arg)")
	commandFlags.BoolVar(&dryRun, "T", false, "No not mutate anything, but print what would have been done")
	commandFlags.BoolVar(&dryRun, "dry-run", false, "No not mutate anything, but print what would have been done")
	commandFlags.BoolVar(&verbose, "v", false, "Print detailed progress messages")
	commandFlags.BoolVar(&verbose, "verbose", false, "Print detailed progress messages")

	commandFlags.Usage = func() {
		PrintHelpMenu(commandFlags, commandname, cliOpts)
	}
	if len(args) < 1 {
		PrintHelpMenu(commandFlags, commandname, cliOpts)
		os.Exit(1)
	}
	err := commandFlags.Parse(args[0:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	var defaultSuiteID uint8 = 1
	switch {
	case newKeyPair:
		err = setup.GeneratePrivateKeys(defaultSuiteID)
	case newSigningKeys:
		err = setup.GenerateSigningKeys(defaultSuiteID)
	case newSendConf:
		err = setup.CreateSendTemplateConfig(confPath)
	case newRecvConf:
		err = setup.CreateRecvTemplateConfig(confPath)
	case removeHeartbeatHost != "":
		err = heartbeats.RemoveHost(removeHeartbeatHost, confPath, dryRun)
	case installSender:
		var inst *setup.Installer
		inst, err = setup.NewInstaller(global.SendMode, defaultSuiteID, dryRun, verbose)
		if err == nil {
			err = inst.RunInstall()
		}
	case installReceiver:
		var inst *setup.Installer
		inst, err = setup.NewInstaller(global.RecvMode, defaultSuiteID, dryRun, verbose)
		if err == nil {
			err = inst.RunInstall()
		}
	case uninstallSender:
		var inst *setup.Installer
		inst, err = setup.NewInstaller(global.SendMode, defaultSuiteID, dryRun, verbose)
		if err == nil {
			err = inst.RunUninstall()
		}
	case uninstallReceiver:
		var inst *setup.Installer
		inst, err = setup.NewInstaller(global.RecvMode, defaultSuiteID, dryRun, verbose)
		if err == nil {
			err = inst.RunUninstall()
		}
	default:
		PrintHelpMenu(commandFlags, commandname, cliOpts)
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
