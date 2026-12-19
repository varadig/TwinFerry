package tui

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/varadig/TwinFerry/internal/conn"
	"github.com/varadig/TwinFerry/internal/look"
	"github.com/varadig/TwinFerry/internal/transfer"
	"github.com/varadig/TwinFerry/internal/vfs"
)

const textColumns = 60

// wrap breaks s into lines of at most width cells, at spaces where possible.
func wrap(s string, width int) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		para = printable(para)
		for textWidth(para) > width {
			cut := head(para, width)
			if i := strings.LastIndexByte(cut, ' '); i > width/2 {
				cut = cut[:i]
			}
			if cut == "" {
				break
			}
			lines = append(lines, cut)
			para = strings.TrimLeft(para[len(cut):], " ")
		}
		lines = append(lines, para)
	}
	return lines
}

func (u *UI) showMessage(title, message string) {
	u.push(&dialog{title: title, width: 50, items: []widget{text(wrap(message, textColumns)...)},
		buttons: []dialogButton{{label: "~O~K"}}})
}

// showError reports a failure the user has to see.
func (u *UI) showError(title string, err error) {
	u.opts.Log.Error(title, "error", err)
	var key *conn.HostKeyError
	if errors.As(err, &key) && key.Changed {
		u.changedKeyDialog(key, nil)
		return
	}
	full := err.Error()
	lines := wrap(full, textColumns)
	if len(lines) > 12 {
		lines = append(lines[:12], string(u.ellipsis()))
	}
	u.push(&dialog{title: title, width: 50, error: true, items: []widget{text(lines...)},
		buttons: []dialogButton{
			{label: "~O~K"},
			{label: "~C~opy", keep: true, action: func() { u.clipboard = []byte(full) }},
		}})
}

func (u *UI) ellipsis() rune {
	if u.ascii {
		return look.ASCII.Ellipsis
	}
	return look.Unicode.Ellipsis
}

// changedKeyDialog offers to replace the record; retry, if set, connects again.
func (u *UI) changedKeyDialog(key *conn.HostKeyError, retry func()) {
	lines := []string{printable(key.Host), "", "The key of this server is not the one on record.",
		"Someone may be intercepting the connection.", ""}
	for _, k := range key.Known {
		lines = append(lines, "Recorded: "+k)
	}
	lines = append(lines, "Offered:  "+key.Fingerprint)
	buttons := []dialogButton{{label: "~C~ancel"}}
	if key.Offered != nil {
		buttons = append(buttons, dialogButton{label: "~R~eplace key", action: func() { u.replaceKeyDialog(key, retry) }})
	}
	buttons = append(buttons, dialogButton{label: "~D~etails", action: func() {
		u.showMessage("Host key", "Replace the key only if you know why it changed, for example the server was "+
			"reinstalled or its address now belongs to another machine.\n\nThe record is in\n"+
			u.opts.Dirs.KnownHostsFile()+"\nor in ~/.ssh/known_hosts.")
	}})
	u.push(&dialog{title: "HOST KEY CHANGED", width: 62, warning: true, items: []widget{text(lines...)}, buttons: buttons})
}

// replaceKeyDialog asks for the word "yes", so that no single key press can
// trust another server.
func (u *UI) replaceKeyDialog(key *conn.HostKeyError, retry func()) {
	in := input("", "")
	u.push(&dialog{title: "Replace host key", width: 62, warning: true,
		items: []widget{
			text(printable(key.Host), "", "Offered: "+key.Fingerprint, "",
				"The old record is dropped and this key is trusted.", "Type yes to replace it:"),
			in,
		},
		buttons: []dialogButton{
			{label: "~O~K", action: func() {
				if strings.TrimSpace(in.String()) != "yes" {
					u.showMessage("Replace host key", "Not replaced: the answer was not yes.")
					return
				}
				go func() {
					err := u.opts.HostKeys.Replace(key.Host, key.Offered)
					u.post(func() {
						switch {
						case err != nil:
							u.showError("Cannot replace the key", err)
						case retry != nil:
							retry()
						}
					})
				}()
			}},
			{label: "~C~ancel"},
		}})
}

// prompt asks for one line of text.
func (u *UI) prompt(title, label, initial string, ok func(string)) {
	in := input("", initial)
	u.push(&dialog{title: title, width: 56, items: []widget{text(label), in},
		buttons: []dialogButton{
			{label: "~O~K", action: func() { ok(in.String()) }},
			{label: "~C~ancel"},
		}})
}

func (u *UI) mkdirDialog() {
	p := u.pane()
	if p.loading {
		return
	}
	u.prompt("Make directory", "Name of the new directory:", "", func(name string) { u.makeDir(p, name) })
}

func (u *UI) maskDialog(on bool) {
	p := u.pane()
	title := "Select"
	if !on {
		title = "Unselect"
	}
	u.prompt(title, "File mask (several separated by ;):", "*", func(m string) { p.markMask(m, on) })
}

func (u *UI) gotoDialog() {
	p := u.pane()
	u.prompt("Go to directory", "Path:", p.dir, func(dir string) {
		if dir != "" {
			if !isAbs(p.sess.fs, dir) {
				dir = p.pathOf(dir)
			}
			u.load(p, p.sess, p.sess.fs.Join(dir), "")
		}
	})
}

func describe(entries []vfs.Entry) string {
	if len(entries) == 1 {
		kind := "file"
		if entries[0].IsDir {
			kind = "directory"
		}
		return kind + " " + fitName(entries[0].Name, 40, '…')
	}
	var size int64
	for _, e := range entries {
		if !e.IsDir {
			size += e.Size
		}
	}
	return fmt.Sprintf("%d items (%s in files)", len(entries), unitSize(size))
}

func (u *UI) deleteDialog() {
	p := u.pane()
	sel := p.selection()
	if len(sel) == 0 || p.loading {
		return
	}
	lines := []string{"Delete " + describe(sel) + "?", "from " + shortenPath(p.sess.label+": "+p.dir, textColumns-5, u.ellipsis())}
	for _, e := range sel {
		if e.IsDir {
			lines = append(lines, "Directories are deleted with all their content.")
			break
		}
	}
	gen := p.gen
	// Cancel is focused, so that Enter alone deletes nothing.
	u.pushFocused(&dialog{title: "Delete", width: 50, error: true, items: []widget{text(lines...)}, def: 1,
		buttons: []dialogButton{
			{label: "~D~elete", action: func() {
				if p.gen == gen {
					u.remove(p, sel)
				}
			}},
			{label: "~C~ancel"},
		}}, 1)
}

var conflictChoices = []struct {
	label  string
	policy string
}{
	{"Ask", "ask"}, {"Overwrite", "overwrite"}, {"Skip", "skip"}, {"Overwrite if newer", "overwrite-if-newer"},
	{"Overwrite if size differs", "overwrite-if-size-differs"}, {"Resume", "resume"}, {"Rename", "rename"},
}

func (u *UI) copyDialog(move bool) {
	p, o := u.pane(), u.other()
	sel := p.selection()
	if len(sel) == 0 || p.loading || o.loading {
		return
	}
	verb := "Copy"
	if move {
		verb = "Move"
	}
	from := make([]string, len(sel))
	for i, e := range sel {
		from[i] = p.pathOf(e.Name)
	}
	suffix := "/"
	if o.sess.fs.Kind() == vfs.Local {
		suffix = string(os.PathSeparator)
	}
	initial := o.dir
	if !strings.HasSuffix(initial, suffix) {
		initial += suffix
	}
	where := "this computer"
	if o.sess.remote() {
		where = o.sess.fs.ID()
	}

	src, dst, base := p.sess, o.sess, o.dir
	strategy := transfer.Plan(src.fs, dst.fs, move)
	hint := text("")
	hint.role, hint.hint = look.Info, true
	switch strategy {
	case transfer.StrategyRename:
		hint.lines[0] = "Renamed on " + src.label + " without copying"
	case transfer.StrategyRelay:
		hint.lines[0] = "Relay via this PC (Direct mode is not available yet)"
	default:
		hint.lines[0] = "Local transfer"
	}

	target := input("", initial)
	mode := radio("Mode", "Auto", "Direct", "Relay")
	mode.disabled[1] = true
	mode.disabled[2] = strategy != transfer.StrategyRelay
	t := u.opts.Settings.Transfer
	preserve := checks("", []string{"Keep date/time", "Keep permissions"}, t.PreserveMTime, t.PreservePermissions)
	labels := make([]string, len(conflictChoices))
	exists := choice("If exists:")
	for i, c := range conflictChoices {
		labels[i] = c.label
		if c.policy == string(t.Conflict) {
			exists.sel = i
		}
	}
	exists.values = labels

	run := func(paused bool) {
		u.startTransfer(transferRequest{
			src: src, dst: dst, from: from, target: target.String(), base: base, paused: paused,
			options: transfer.Options{
				Recursive: true, Move: move, Conflict: policyOf(exists.sel), Symlinks: t.Symlinks,
				PreserveMTime: preserve.on[0], PreservePermissions: preserve.on[1],
			},
		})
		clear(p.marks)
	}
	u.push(&dialog{title: verb, width: 56,
		items: []widget{
			text(verb+" "+describe(sel)+" to:", fitName(where, 50, u.ellipsis())), target,
			text(""), mode, hint, preserve, exists,
		},
		buttons: []dialogButton{
			{label: verb[:0] + "~" + verb[:1] + "~" + verb[1:], action: func() { run(false) }},
			{label: "~Q~ueue", action: func() { run(true) }},
			{label: "C~a~ncel"},
		}})
}

func (u *UI) confirmQuit() {
	active := u.starting > 0 || slices.ContainsFunc(u.jobs, func(j *jobView) bool { return !j.finished })
	if !active {
		u.quit()
		return
	}
	u.pushFocused(&dialog{title: "Quit", width: 50, def: 1,
		items: []widget{text("Transfers are not finished. Quitting cancels them.")},
		buttons: []dialogButton{
			{label: "~Q~uit", action: func() { u.quit() }},
			{label: "~C~ancel"},
		}}, 1)
}

var helpText = []string{
	"Tab            switch panel        Enter      open directory",
	"Backspace      parent directory    Space/Ins  select (size of a dir)",
	"+ / - / *      select by mask      Ctrl+A     select all",
	"Ctrl+R         refresh             Ctrl+1/2/3 brief/full/detailed",
	"Ctrl+N/Ctrl+D  connect/disconnect  Alt+F1/F2  left/right location",
	"Ctrl+U         swap panels         Ctrl+Q     transfer queue",
	"Ctrl+L         log                 Ctrl+F5    zoom queue or log",
	"Type to filter the panel; Backspace edits, Esc clears.",
	"",
	"F1 Help  F2 Rename  F5 Copy  F6 Move  F7 MkDir  F8 Delete",
	"F9 Menu  F10 Quit",
	"Without F-keys: Esc then 1..9, 0",
}

func (u *UI) showHelp() {
	lines := helpText
	if u.opts.Host != nil {
		lines = append(slices.Clip(lines), "Ctrl+= / Ctrl+- / Ctrl+0: font size", "",
			"Font: Px437 IBM VGA 9x16 by VileR, int10h.org (CC BY-SA 4.0)")
	}
	u.push(&dialog{title: "Help", width: 68, items: []widget{text(lines...)},
		buttons: []dialogButton{{label: "~C~lose"}}})
}

func (u *UI) themeDialog() {
	names := look.Shipped()
	list := &listBox{rows: len(names), items: names, sel: max(0, slices.Index(names, u.opts.Settings.UI.Theme))}
	d := &dialog{title: "Theme", width: 30, items: []widget{list}}
	apply := func() {
		u.opts.Settings.UI.Theme = names[list.sel]
		u.applyLook()
	}
	list.enter = func() { u.closeDialog(d); apply() }
	d.buttons = []dialogButton{{label: "~O~K", action: apply}, {label: "~C~ancel"}}
	u.push(d)
}

// logTail returns the last lines of the log file.
func logTail(path string) ([]string, error) {
	const maxBytes = 64 << 10
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	offset := max(0, info.Size()-maxBytes)
	data := make([]byte, info.Size()-offset)
	if _, err := f.ReadAt(data, offset); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	lines := strings.Split(string(bytes.TrimRight(data, "\n")), "\n")
	if offset > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	return lines, nil
}

var logRoles = map[string]look.Role{
	`"level":"DEBUG"`: look.LogDebug, `"level":"INFO"`: look.LogInfo,
	`"level":"WARN"`: look.LogWarn, `"level":"ERROR"`: look.LogError,
}

func (u *UI) logDialog() {
	list := &listBox{rows: 14, items: []string{"Loading" + "..."}}
	d := &dialog{title: "Log", width: 76, zoom: true, items: []widget{list},
		buttons: []dialogButton{{label: "~C~lose"}}}
	u.push(d)
	file := u.opts.Dirs.LogFile()
	go func() {
		lines, err := logTail(file)
		u.post(func() {
			if err != nil {
				list.items = []string{err.Error()}
				return
			}
			list.items, list.roles = make([]string, len(lines)), make([]look.Role, len(lines))
			for i, line := range lines {
				for mark, role := range logRoles {
					if strings.Contains(line, mark) {
						list.roles[i] = role
					}
				}
				// Keeps the time of day and drops the JSON noise.
				if j := strings.IndexByte(line, 'T'); j > 0 && len(line) > j+9 {
					line = line[j+1:j+9] + " " + strings.NewReplacer(`"level":`, "", `"msg":`, "", `"`, "").Replace(line[strings.IndexByte(line, ',')+1:])
				}
				list.items[i] = strings.TrimSuffix(line, "}")
			}
			list.sel = len(lines) - 1
		})
	}()
}
