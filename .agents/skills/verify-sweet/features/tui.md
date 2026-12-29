# tui

On a TTY, `sweet` opens the full-screen TUI (alternate screen, model name in the header, input box) and streams the reply.

## Sub-features

- `tui`: start in a PTY (100x30), type `hello tui` + Enter → the screen shows the model name `VERIFY-MODEL` and the reply `VERIFY-ECHO: hello tui`; Ctrl-C twice exits.

## How to get to it (user POV)

- Run `sweet` in a terminal and type a prompt.

## Driving it with control-sweet

Preconditions: `launch` succeeded; the drive forks its own PTY and sets the window size to 100x30 (the TUI draws nothing at size 0).

- Run: `.agents/skills/verify-sweet/control-sweet.py drive tui`
- Observe: `PASS tui`; evidence at `/tmp/sweet-verify/evidence/$RUN_ID/tui.txt` holds the raw byte count and the ANSI-stripped screen text.

## Gotchas

- A PTY without a window size (0x0) makes the TUI draw nothing; `drive tui` sets TIOCSWINSZ before typing.
- The fake Pi answers `get_state`/`get_tree`/`get_messages`/`get_commands`; a missing handler leaves the TUI waiting on startup.
- Writing to the PTY after the child exits raises EIO; the driver tolerates it.
