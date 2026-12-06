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
	aliases                   []string
	children                  []*command
}

// Aliases share a node, so "int" is not ambiguous between interface/interfaces.
var showCommand = &command{name: "show", children: []*command{
	{name: "interfaces", aliases: []string{"interface"}, children: []*command{
		{name: "brief", description: "Show interface status, speed and description", action: "interfaces"},
	}},
	{name: "version", description: "Show ClyNoS version and device information", action: "version"},
}}

var commands = []*command{
	showCommand,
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
	{name: "hostname", argument: "<hostname>", description: "Set the device hostname", action: "hostname"},
	{name: "help", aliases: []string{"?"}, description: "Show available commands (also: ?)", action: "help"},
	{name: "exit", description: "Return to operational mode", action: "exit"},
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
		if len(c.children) > 0 {
			listCommands(w, c.children, name)
		} else {
			if c.argument != "" {
				name += " " + c.argument
			}
			// Explicit CRLF also on the last line: a PTY does not normalize output.
			fmt.Fprintf(w, "  %-24s %s\r\n", name, c.description)
		}
	}
}

// writeHelp supports both a complete keyword followed by a space ("show ?")
// and a partially typed keyword ("show int b?").
func writeHelp(w io.Writer, candidates []*command, input string) bool {
	words := strings.Fields(strings.ToLower(input))
	prefix := ""
	partial := ""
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
				fmt.Fprintf(w, "  %-24s Device name (1-%d letters, digits, dots, underscores or hyphens)\r\n", c.argument, device.MaxHostnameLength)
			case 1:
				fmt.Fprint(w, "  <cr>                     Execute this command\r\n")
			default:
				fmt.Fprint(w, "% Too many arguments.\r\n")
				return false
			}
			return true
		}
		prefix = strings.TrimSpace(prefix + " " + c.name)
		candidates = c.children
	}
	if len(candidates) == 0 && partial == "" {
		fmt.Fprint(w, "  <cr>                     Execute this command\r\n")
		return true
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
