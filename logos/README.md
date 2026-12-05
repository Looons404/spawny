# Harness logos

24x24 PNGs shown spinning in the picker (`internal/tui/logo.go`), one per
harness id, plus `default.png` for harnesses without one. They are embedded
into the binary (`assets.go`). Logos are trademarks of their owners and are
only used to identify each tool.

Sources:

- [LobeHub Icons](https://github.com/lobehub/lobe-icons) (`@lobehub/icons-static-svg`, MIT):
  antigravity, claude (Claude Code), cline, codebuddy, codex, copilot (GitHub
  Copilot), deepseek, grok, kilo, kimi, kiro, minimax, muse (Meta Muse), opencode,
  pi, qwen, stepcode (StepFun), vibe (Mistral).
- The projects' own sites: fx (fx.sh favicon), t3code (T3 Code repository icon).
- Supplied by the maintainer: crush (Crush mascot), droid (Factory), freebuff.
- mimo: the "MIMO" line of Xiaomi's wordmark (LobeHub `xiaomimimo`), restacked
  as MI / MO so it reads at 24 px; Xiaomi publishes no icon-only mark.
- Monogram drawn for Spawny: default.

To add one: render the logo at 256 px with a transparent background, crop it
to its bounding box, pad it to a square and downscale to 24x24 (Lanczos).
White-only logos are tinted to the terminal's foreground at runtime (or to a
brand color listed in `monoTint`).
