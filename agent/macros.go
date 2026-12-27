package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"strings"
)

// MacroConfig define un comando personalizado en config.json.
type MacroConfig struct {
	ID    string   `json:"id"`
	Label string   `json:"label,omitempty"`
	Cmd   []string `json:"cmd"`
}

// AppConfig representa la configuración opcional en config.json.
type AppConfig struct {
	Macros []MacroConfig `json:"macros"`
}

type macroCandidate struct {
	require []string // Binarios requeridos en PATH (por defecto se valida cmd[0])
	cmd     []string
}

var customMacros = map[string][]string{}

// loadConfig carga config.json si existe en la raíz del proyecto.
// Es 100% opcional: si no existe, el agente usa los fallbacks automáticos.
func loadConfig(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("No se pudo leer %s: %v (usando macros por defecto)", path, err)
		}
		return
	}

	var cfg AppConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		log.Printf("Error al parsear %s: %v (usando macros por defecto)", path, err)
		return
	}

	loaded := 0
	for _, m := range cfg.Macros {
		if m.ID != "" && len(m.Cmd) > 0 && m.Cmd[0] != "" {
			customMacros[m.ID] = m.Cmd
			loaded++
		}
	}
	if loaded > 0 {
		log.Printf("Configuración cargada desde %s (%d macro(s) personalizadas)", path, loaded)
	}
}

// startDetached lanza un comando sin bloquear el WebSocket y recolecta su salida
// en una goroutine para no dejar procesos zombi.
func startDetached(name string, args ...string) {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		log.Printf("No se pudo iniciar macro (%s): %v", name, err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

func allInPath(bins []string) bool {
	for _, b := range bins {
		if _, err := exec.LookPath(b); err != nil {
			return false
		}
	}
	return true
}

// runFirstAvailable prueba comandos en orden y ejecuta el primero cuyos
// binarios existan en el PATH.
func runFirstAvailable(macroID string, candidates []macroCandidate) {
	for _, c := range candidates {
		if len(c.cmd) == 0 {
			continue
		}
		reqs := c.require
		if len(reqs) == 0 {
			reqs = []string{c.cmd[0]}
		}
		if allInPath(reqs) {
			startDetached(c.cmd[0], c.cmd[1:]...)
			return
		}
	}
	log.Printf("Ningún comando disponible para la macro %q", macroID)
}

// getGraphicalSessionID devuelve el ID de la sesión gráfica actual para loginctl.
func getGraphicalSessionID() string {
	if id := strings.TrimSpace(os.Getenv("XDG_SESSION_ID")); id != "" {
		return id
	}
	if user := strings.TrimSpace(os.Getenv("USER")); user != "" {
		if out, err := exec.Command("loginctl", "show-user", user, "-p", "Display", "--value").Output(); err == nil {
			if id := strings.TrimSpace(string(out)); id != "" {
				return id
			}
		}
	}
	return "auto"
}

// readPCLocked detecta si la sesión está bloqueada usando loginctl o ScreenSaver por D-Bus.
func readPCLocked() bool {
	if _, err := exec.LookPath("loginctl"); err == nil {
		sessionID := getGraphicalSessionID()
		if out, err := exec.Command("loginctl", "show-session", sessionID, "-p", "LockedHint", "--value").Output(); err == nil {
			val := strings.ToLower(strings.TrimSpace(string(out)))
			if val == "yes" {
				return true
			}
			if val == "no" {
				return false
			}
		}
	}

	if _, err := exec.LookPath("gdbus"); err == nil {
		for _, target := range [][2]string{
			{"org.gnome.ScreenSaver", "/org/gnome/ScreenSaver"},
			{"org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver"},
		} {
			out, err := exec.Command(
				"gdbus", "call", "--session",
				"--dest", target[0],
				"--object-path", target[1],
				"--method", target[0]+".GetActive",
			).Output()
			if err == nil {
				return strings.Contains(string(out), "true")
			}
		}
	}

	return false
}

// readMicMuted detecta si el micrófono por defecto está silenciado (PipeWire o PulseAudio).
func readMicMuted() bool {
	if _, err := exec.LookPath("wpctl"); err == nil {
		out, err := exec.Command("wpctl", "get-volume", "@DEFAULT_AUDIO_SOURCE@").Output()
		if err == nil {
			return strings.Contains(string(out), "[MUTED]")
		}
		return false
	}

	if _, err := exec.LookPath("pactl"); err == nil {
		cmd := exec.Command("pactl", "get-source-mute", "@DEFAULT_SOURCE@")
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		if out, err := cmd.Output(); err == nil {
			return strings.Contains(strings.ToLower(string(out)), "yes")
		}
	}

	return false
}

// wakeScreen enciende el monitor de forma segura sin desbloquear la sesión ni saltear la contraseña.
func wakeScreen() {
	// GNOME Wayland: solo saca el monitor del modo ahorro (PowerSaveMode = 0), nunca desbloquea
	if _, err := exec.LookPath("busctl"); err == nil {
		if err := exec.Command(
			"busctl", "--user", "set-property",
			"org.gnome.Mutter.DisplayConfig",
			"/org/gnome/Mutter/DisplayConfig",
			"org.gnome.Mutter.DisplayConfig",
			"PowerSaveMode", "i", "0",
		).Run(); err == nil {
			return
		}
	}

	if _, err := exec.LookPath("gdbus"); err == nil {
		// Fallback GNOME Wayland con gdbus si no está busctl
		if err := exec.Command(
			"gdbus", "call", "--session",
			"--dest", "org.gnome.Mutter.DisplayConfig",
			"--object-path", "/org/gnome/Mutter/DisplayConfig",
			"--method", "org.freedesktop.DBus.Properties.Set",
			"org.gnome.Mutter.DisplayConfig", "PowerSaveMode", "<int32 0>",
		).Run(); err == nil {
			return
		}
		// Fallback estándar FreeDesktop (KDE Plasma): solo simula actividad sin desbloquear
		if err := exec.Command(
			"gdbus", "call", "--session",
			"--dest", "org.freedesktop.ScreenSaver",
			"--object-path", "/org/freedesktop/ScreenSaver",
			"--method", "org.freedesktop.ScreenSaver.SimulateUserActivity",
		).Run(); err == nil {
			return
		}
	}

	// Fallback X11
	runFirstAvailable("wake", []macroCandidate{
		{cmd: []string{"xset", "dpms", "force", "on"}},
	})
}

// executeMacro ejecuta primero el override de config.json (si existe) y si no
// recurre a los fallbacks multi-distro autodetectados.
func executeMacro(id string) {
	if customCmd, ok := customMacros[id]; ok {
		startDetached(customCmd[0], customCmd[1:]...)
		return
	}

	switch id {
	case "lock":
		runFirstAvailable(id, []macroCandidate{
			{cmd: []string{"loginctl", "lock-session"}},
			{cmd: []string{"hyprlock"}},
			{cmd: []string{"swaylock"}},
			{cmd: []string{"xdg-screensaver", "lock"}},
		})

	case "wake":
		go wakeScreen()

	case "mute-mic":
		runFirstAvailable(id, []macroCandidate{
			{cmd: []string{"wpctl", "set-mute", "@DEFAULT_AUDIO_SOURCE@", "toggle"}},
			{cmd: []string{"pactl", "set-source-mute", "@DEFAULT_SOURCE@", "toggle"}},
		})

	case "terminal":
		runFirstAvailable(id, []macroCandidate{
			{cmd: []string{"ptyxis", "--new-window"}},
			{cmd: []string{"gnome-terminal"}},
			{cmd: []string{"konsole"}},
			{cmd: []string{"kitty"}},
			{cmd: []string{"alacritty"}},
			{cmd: []string{"xfce4-terminal"}},
			{cmd: []string{"xterm"}},
		})

	case "screenshot":
		runFirstAvailable(id, []macroCandidate{
			{cmd: []string{"flameshot", "gui"}},
			{cmd: []string{"gnome-screenshot", "-i"}},
			{cmd: []string{"spectacle"}},
			{cmd: []string{"xfce4-screenshooter"}},
			{
				require: []string{"sh", "grim", "slurp", "wl-copy"},
				cmd:     []string{"sh", "-c", `grim -g "$(slurp)" - | wl-copy`},
			},
			{
				// Fallback nativo de Wayland (GNOME / KDE modernos) vía XDG Desktop Portal
				cmd: []string{
					"gdbus", "call", "--session",
					"--dest", "org.freedesktop.portal.Desktop",
					"--object-path", "/org/freedesktop/portal/desktop",
					"--method", "org.freedesktop.portal.Screenshot.Screenshot",
					"", "{'interactive': <true>}",
				},
			},
		})

	default:
		log.Printf("Macro desconocida: %q", id)
	}
}
