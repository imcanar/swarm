package main

import (
	_ "embed"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed linux/swarm.svg
var iconSVG []byte

const desktopID = "swarm.desktop"

// desktopEntry is the menu entry that also opens acestream:// links; Exec
// follows the binary wherever the viewer extracted it.
func desktopEntry(exe string) string {
	return "[Desktop Entry]\nType=Application\nName=Swarm\nComment=Watch AceStream channels\n" +
		"Exec=" + execArg(exe) + " %u\nIcon=swarm\nTerminal=false\nStartupWMClass=swarm\n" +
		"Categories=AudioVideo;Video;Player;\nMimeType=x-scheme-handler/acestream;\n"
}

// execArg writes one argument of Exec= as the Desktop Entry spec reads it
// back, in three layers: quoted, with \ " ` $ escaped inside the quotes; then
// as a string value, whose own escapes (\\ \n \t \r) are undone first, so
// every backslash is doubled again; and % doubled, or it is a field code.
// A folder named "50%" or "a\b" otherwise ran another path, or none.
func execArg(s string) string {
	quoted := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`).Replace(s) + `"`
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`, `%`, `%%`).Replace(quoted)
}

// ensureRegistered puts Swarm in the applications menu and makes it open
// acestream:// links for this user (no root), asking first if another app has them.
func ensureRegistered(exe, dataDir string) {
	share := os.Getenv("XDG_DATA_HOME")
	if share == "" {
		home, _ := os.UserHomeDir()
		share = filepath.Join(home, ".local", "share")
	}
	apps, icons := filepath.Join(share, "applications"), filepath.Join(share, "icons", "hicolor", "scalable", "apps")
	for path, b := range map[string][]byte{
		filepath.Join(apps, desktopID):    []byte(desktopEntry(exe)),
		filepath.Join(icons, "swarm.svg"): iconSVG,
	} {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, b, 0o644); err != nil {
			log.Print("register: ", err)
			return
		}
	}
	exec.Command("update-desktop-database", apps).Run() // optional: menus also rescan alone

	if _, err := exec.LookPath("xdg-mime"); err != nil {
		log.Print("register acestream://: no xdg-mime")
		return
	}
	out, _ := exec.Command("xdg-mime", "query", "default", "x-scheme-handler/acestream").Output()
	current := strings.TrimSpace(string(out))
	if current == desktopID {
		current = exe // ours: registrationDecision then leaves it alone
	}
	s := loadSettings(dataDir)
	switch registrationDecision(current, exe, s.HandleLinks) {
	case regNothing:
		return
	case regAsk:
		yes, asked := askYesNo(txtOpenLinks)
		if !asked {
			return // no way to ask here: leave the other app, ask next time
		}
		updateSettings(dataDir, func(s *settings) { s.HandleLinks = &yes })
		if !yes {
			return
		}
	}
	if err := exec.Command("xdg-mime", "default", desktopID, "x-scheme-handler/acestream").Run(); err != nil {
		log.Print("register acestream://: ", err)
	}
}

// askYesNo asks with whichever dialog tool the desktop has; asked is false when there is none.
func askYesNo(text string) (yes, asked bool) {
	for _, c := range [][]string{
		{"zenity", "--question", "--title=Swarm", "--text=" + text},
		{"kdialog", "--title", "Swarm", "--yesno", text},
	} {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		err := exec.Command(c[0], c[1:]...).Run()
		if _, isExit := err.(*exec.ExitError); err != nil && !isExit {
			continue
		}
		return err == nil, true
	}
	return false, false
}

// alert tells the user something went wrong before any window exists.
func alert(text string) {
	for _, c := range [][]string{
		{"zenity", "--error", "--title=Swarm", "--no-markup", "--text=" + text},
		{"kdialog", "--title", "Swarm", "--error", text},
		{"notify-send", "--urgency=critical", "Swarm", text},
	} {
		if exec.Command(c[0], c[1:]...).Run() == nil {
			return
		}
	}
	os.Stderr.WriteString(text + "\n") // started from a terminal, at least
}
