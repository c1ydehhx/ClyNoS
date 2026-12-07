package cli

import (
	"clynos/internal/device"
	"fmt"
	"io"
	"strings"
)

type command struct {
	name, description, action string
	argument                  string
	argumentHelp              string
	multiple                  bool
	aliases                   []string
	children                  []*command
}

// Aliases share a node, so "int" is not ambiguous between interface/interfaces.
var showCommand = &command{name: "show", children: []*command{
	{name: "mac-address", description: "Show device and interface physical MAC addresses", action: "mac-address"},
	{name: "interfaces", aliases: []string{"interface"}, children: []*command{
		{name: "brief", description: "Show interface status, speed and description", action: "interfaces"},
	}},
	{name: "version", description: "Show ClyNoS version and device information", action: "version"},
	{name: "running-config", description: "Show the running configuration", action: "running", children: []*command{
		{name: "interface", argument: "<interface>", argumentHelp: "Existing interface name (see show interfaces brief)", description: "Show one interface's running configuration", action: "running-interface"},
	}},
	{name: "startup-config", description: "Show the saved startup configuration", action: "startup"},
}}

// Interface-only show commands use a separate tree without changing other modes.
var interfaceShowCommand = &command{name: "show", children: append([]*command{
	{name: "this", description: "Show the selected interface's running configuration", action: "this"},
}, showCommand.children...)}

var interfaceCommand = &command{name: "interface", argument: "<interface>", argumentHelp: "Existing interface name (see show interfaces brief)", description: "Enter interface configuration mode", action: "interface"}
var copyCommand = &command{name: "copy", children: []*command{
	{name: "running-config", children: []*command{
		{name: "startup-config", description: "Save running configuration for next startup", action: "save"},
	}},
}}
var dirCommand = &command{name: "dir", description: "List saved configuration files", action: "dir"}
var catCommand = &command{name: "cat", argument: "<filename>", argumentHelp: device.StartupFilename, description: "Display a saved configuration file", action: "cat"}

var commands = []*command{
	showCommand,
	copyCommand, dirCommand, catCommand,
	{name: "configure", children: []*command{
		{name: "terminal", description: "Enter configuration mode", action: "configure"},
	}},
	{name: "help", aliases: []string{"?"}, description: "Show available commands (also: ?)", action: "help"},
	{name: "exit", description: "End this session", action: "exit"},
	{name: "quit", description: "End this session", action: "quit"},
}

// Hostname is deliberately absent from operational mode, including its help.
var configCommands = []*command{
	showCommand, // Keep show commands available while configuring the device.
	copyCommand, dirCommand, catCommand,
	{name: "hostname", argument: "<hostname>", argumentHelp: fmt.Sprintf("Device name (1-%d letters, digits, dots, underscores or hyphens)", device.MaxHostnameLength), description: "Set the device hostname", action: "hostname"},
	interfaceCommand,
	{name: "help", aliases: []string{"?"}, description: "Show available commands (also: ?)", action: "help"},
	{name: "exit", description: "Return to operational mode", action: "exit"},
	{name: "end", description: "Return to operational mode", action: "end"},
	{name: "quit", description: "End this session", action: "quit"},
}

var interfaceCommands = []*command{
	interfaceShowCommand,
	{name: "where", description: "Show the selected interface name", action: "where"},
	copyCommand, dirCommand, catCommand,
	interfaceCommand,
	{name: "description", argument: "<text>", argumentHelp: fmt.Sprintf("Interface description (up to %d printable ASCII characters)", device.MaxDescriptionLength), multiple: true, description: "Set the interface description", action: "description"},
	{name: "shutdown", description: "Administratively disable the interface", action: "shutdown"},
	{name: "no", children: []*command{
		{name: "shutdown", description: "Administratively enable the interface", action: "no-shutdown"},
		{name: "description", description: "Clear the interface description", action: "no-description"},
	}},
	{name: "help", aliases: []string{"?"}, description: "Show available commands (also: ?)", action: "help"},
	{name: "exit", description: "Return to global configuration mode", action: "exit"},
	{name: "end", description: "Return to operational mode", action: "end"},
	{name: "quit", description: "End this session", action: "quit"},
}

func matches(c *command, word string) bool {
	if strings.HasPrefix(c.name, word) {
		return true
	}
	for _, alias := range c.aliases {
		if strings.HasPrefix(alias, word) {
			return true
		}
	}
	return false
}

func match(candidates []*command, word string) (*command, string) {
	word = strings.ToLower(word)
	// An exact keyword takes precedence over other keywords with the same prefix.
	for _, c := range candidates {
		if c.name == word {
			return c, ""
		}
		for _, alias := range c.aliases {
			if alias == word {
				return c, ""
			}
		}
	}
	var found *command
	for _, c := range candidates {
		if matches(c, word) {
			if found != nil {
				return nil, "Ambiguous"
			}
			found = c
		}
	}
	if found == nil {
		return nil, "Unknown"
	}
	return found, ""
}

func resolve(candidates []*command, words []string) (*command, []string, string) {
	var c *command
	for i, word := range words {
		var problem string
		c, problem = match(candidates, word)
		if problem != "" {
			return nil, nil, problem
		}
		if c.argument != "" {
			return c, words[i+1:], ""
		}
		candidates = c.children
	}
	return c, nil, ""
}

func writeCommandError(w io.Writer, input, problem string) {
	fmt.Fprintf(w, "%% %s command: %s\r\nType 'help' for available commands.\r\n", problem, input)
}

func listCommands(w io.Writer, candidates []*command, prefix string) {
	for _, c := range candidates {
		name := strings.TrimSpace(prefix + " " + c.name)
		if c.action != "" {
			usage := name
			if c.argument != "" {
				usage += " " + c.argument
			}
			// Explicit CRLF also on the last line: a PTY does not normalize output.
			fmt.Fprintf(w, "  %-24s %s\r\n", usage, c.description)
		}
		if len(c.children) > 0 {
			listCommands(w, c.children, name)
		}
	}
}

// writeHelp supports both a complete keyword followed by a space ("show ?")
// and a partially typed keyword ("show int b?").
func writeHelp(w io.Writer, candidates []*command, input string) bool {
	words := strings.Fields(strings.ToLower(input))
	prefix := ""
	partial := ""
	var resolved *command
	if len(words) > 0 && !strings.HasSuffix(input, " ") && !strings.HasSuffix(input, "\t") {
		partial = words[len(words)-1]
		words = words[:len(words)-1]
	}
	for i, word := range words {
		c, problem := match(candidates, word)
		if problem != "" {
			writeCommandError(w, input, problem)
			return false
		}
		if c.argument != "" {
			count := len(words) - i - 1
			if partial != "" {
				count++
			}
			switch count {
			case 0:
				fmt.Fprintf(w, "  %-24s %s\r\n", c.argument, c.argumentHelp)
			default:
				if count > 1 && !c.multiple {
					fmt.Fprint(w, "% Too many arguments.\r\n")
					return false
				}
				fmt.Fprint(w, "  <cr>                     Execute this command\r\n")
			}
			return true
		}
		prefix = strings.TrimSpace(prefix + " " + c.name)
		candidates = c.children
		resolved = c
	}
	if partial == "" && resolved != nil && resolved.action != "" {
		fmt.Fprint(w, "  <cr>                     Execute this command\r\n")
		if len(candidates) == 0 {
			return true
		}
	}
	var selected []*command
	for _, c := range candidates {
		if matches(c, partial) {
			selected = append(selected, c)
		}
	}
	if len(selected) == 0 {
		writeCommandError(w, input, "Unknown")
		return false
	}
	listCommands(w, selected, prefix)
	return true
}
