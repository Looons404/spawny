package cli

import "testing"

func TestStripBlock(t *testing.T) {
	in := "alias ll=ls\n" + rcBegin + "\nexport PATH=\"$HOME/.local/share/spawny/bin:$PATH\"\n" + rcEnd + "\nexport EDITOR=vim\n"
	if got, want := stripBlock(in), "alias ll=ls\nexport EDITOR=vim\n"; got != want {
		t.Errorf("stripBlock = %q, want %q", got, want)
	}
	plain := "a\nb\n# <<< spawny <<<\n"
	if got := stripBlock(plain); got != plain {
		t.Errorf("a lone end marker must not change anything: %q", got)
	}
}
