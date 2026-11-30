package setup

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Prompter asks questions in a terminal. Pressing Enter takes the default.
type Prompter struct {
	in  *bufio.Reader
	out io.Writer
}

// NewPrompter reads answers from in and writes questions to out.
func NewPrompter(in io.Reader, out io.Writer) *Prompter {
	return &Prompter{in: bufio.NewReader(in), out: out}
}

func (p *Prompter) line() string {
	s, _ := p.in.ReadString('\n')
	return strings.TrimSpace(s)
}

// Say prints a paragraph.
func (p *Prompter) Say(format string, args ...any) {
	fmt.Fprintf(p.out, format+"\n", args...)
}

// Ask reads a line of text.
func (p *Prompter) Ask(question, def string) string {
	if def != "" {
		fmt.Fprintf(p.out, "%s [%s]: ", question, def)
	} else {
		fmt.Fprintf(p.out, "%s: ", question)
	}
	if s := p.line(); s != "" {
		return s
	}
	return def
}

// AskInt reads a whole number within [lo, hi].
func (p *Prompter) AskInt(question string, def, lo, hi int) int {
	for {
		s := p.Ask(question, strconv.Itoa(def))
		n, err := strconv.Atoi(s)
		if err == nil && n >= lo && n <= hi {
			return n
		}
		p.Say("  Please enter a number from %d to %d.", lo, hi)
	}
}

// YesNo asks a yes/no question.
func (p *Prompter) YesNo(question string, def bool) bool {
	hint := "y/N"
	if def {
		hint = "Y/n"
	}
	for {
		fmt.Fprintf(p.out, "%s [%s]: ", question, hint)
		switch strings.ToLower(p.line()) {
		case "":
			return def
		case "y", "yes":
			return true
		case "n", "no":
			return false
		}
		p.Say("  Please answer y or n.")
	}
}

// Choose shows numbered options and returns the index picked.
func (p *Prompter) Choose(question string, options []string, def int) int {
	p.Say("%s", question)
	for i, o := range options {
		p.Say("  %d) %s", i+1, o)
	}
	n := p.AskInt("Choose", def+1, 1, len(options))
	return n - 1
}
