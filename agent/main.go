package main

import (
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/mem"
	"github.com/shirou/gopsutil/v3/net"
)

// Metrics es lo que la PC le envía al celular cada segundo.
type Metrics struct {
	CPUPercent float64 `json:"cpu_percent"`
	RAMPercent float64 `json:"ram_percent"`
	RAMUsedGB  float64 `json:"ram_used_gb"`
	RAMTotalGB float64 `json:"ram_total_gb"`
	CPUTempC   float64 `json:"cpu_temp_c"`
	GPUTempC   float64 `json:"gpu_temp_c"`
	NetDownKBs float64 `json:"net_down_kbs"`
	NetUpKBs   float64 `json:"net_up_kbs"`
	DiskUsedP  float64 `json:"disk_percent"`

	// Estado multimedia y macros
	MediaTitle  string `json:"media_title"`
	MediaArtist string `json:"media_artist"`
	MediaStatus string `json:"media_status"` // "Playing", "Paused", "Stopped"
	MediaArt    string `json:"media_art"`    // Ruta local "/art?v=N" o "" si no hay portada
	Volume      int    `json:"volume"`
	PCLocked    bool   `json:"pc_locked"`
	MicMuted    bool   `json:"mic_muted"`
}

// Command es lo que el celular le envía a la PC cuando tocás un botón.
type Command struct {
	Action string `json:"action"` // "media" | "volume" | "macro"
	Cmd    string `json:"cmd"`    // "play-pause" | "next" | "prev" | "lock" | "wake" | "mute-mic" | "terminal" | "screenshot"
	Value  int    `json:"value"`  // 0..100 para volumen
}

const maxArtBytes = 10 << 20 // 10 MB

type artCache struct {
	mu          sync.RWMutex
	readyKey    string
	fetchingKey string
	failedKey   string
	failedAt    time.Time
	version     uint64
	data        []byte
	contentType string
}

var (
	upgrader = websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	mediaArt   artCache
	httpClient = &http.Client{Timeout: 5 * time.Second}
)

func loadArtBytes(rawURL string) ([]byte, string, error) {
	switch {
	case strings.HasPrefix(rawURL, "file://") || strings.HasPrefix(rawURL, "/"):
		filePath := rawURL
		if strings.HasPrefix(rawURL, "file://") {
			u, err := url.Parse(rawURL)
			if err != nil {
				return nil, "", err
			}
			filePath = u.Path
		}
		f, err := os.Open(filePath)
		if err != nil {
			return nil, "", err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxArtBytes))
		if err != nil {
			return nil, "", err
		}
		return data, http.DetectContentType(data), nil

	case strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://"):
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("User-Agent", "PocketDeck/1.0")
		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, "", fmt.Errorf("status %d", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxArtBytes))
		if err != nil {
			return nil, "", err
		}
		ct := resp.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "image/") {
			ct = http.DetectContentType(data)
		}
		return data, ct, nil

	case strings.HasPrefix(rawURL, "data:"):
		meta, payload, ok := strings.Cut(rawURL[len("data:"):], ",")
		if !ok || !strings.Contains(meta, ";base64") {
			return nil, "", fmt.Errorf("data URI no soportado")
		}
		data, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return nil, "", err
		}
		ct := strings.Split(meta, ";")[0]
		if ct == "" {
			ct = http.DetectContentType(data)
		}
		return data, ct, nil

	default:
		return nil, "", fmt.Errorf("esquema de portada no soportado: %s", rawURL)
	}
}

func fetchAndCacheArt(rawURL, cacheKey string) {
	data, ct, err := loadArtBytes(rawURL)

	mediaArt.mu.Lock()
	defer mediaArt.mu.Unlock()

	if mediaArt.fetchingKey != cacheKey {
		return
	}
	mediaArt.fetchingKey = ""

	if err != nil || len(data) == 0 {
		log.Printf("No se pudo cargar portada (%s): %v", rawURL, err)
		mediaArt.failedKey = cacheKey
		mediaArt.failedAt = time.Now()
		return
	}

	mediaArt.readyKey = cacheKey
	mediaArt.failedKey = ""
	mediaArt.version++
	mediaArt.data = data
	mediaArt.contentType = ct
}

// resolveMediaArt obtiene y cachea la portada en la PC para servirla por /art
// a través del túnel USB (así funciona incluso con rutas file:// o sin Wi-Fi en el celular).
func resolveMediaArt(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		mediaArt.mu.Lock()
		mediaArt.readyKey = ""
		mediaArt.fetchingKey = ""
		mediaArt.data = nil
		mediaArt.contentType = ""
		mediaArt.mu.Unlock()
		return ""
	}

	cacheKey := rawURL
	isLocal := strings.HasPrefix(rawURL, "file://") || strings.HasPrefix(rawURL, "/") || strings.HasPrefix(rawURL, "data:")
	if strings.HasPrefix(rawURL, "file://") || strings.HasPrefix(rawURL, "/") {
		filePath := rawURL
		if strings.HasPrefix(rawURL, "file://") {
			if u, err := url.Parse(rawURL); err == nil {
				filePath = u.Path
			}
		}
		if info, err := os.Stat(filePath); err == nil {
			cacheKey = fmt.Sprintf("%s#%d", rawURL, info.ModTime().UnixNano())
		}
	}

	mediaArt.mu.Lock()
	if mediaArt.readyKey == cacheKey && len(mediaArt.data) > 0 {
		v := mediaArt.version
		mediaArt.mu.Unlock()
		return fmt.Sprintf("/art?v=%d", v)
	}
	if mediaArt.readyKey != "" && mediaArt.readyKey != cacheKey {
		mediaArt.readyKey = ""
		mediaArt.data = nil
		mediaArt.contentType = ""
	}
	if mediaArt.fetchingKey == cacheKey {
		mediaArt.mu.Unlock()
		return ""
	}
	if mediaArt.failedKey == cacheKey && time.Since(mediaArt.failedAt) < 5*time.Second {
		mediaArt.mu.Unlock()
		return ""
	}
	mediaArt.fetchingKey = cacheKey
	mediaArt.mu.Unlock()

	if isLocal {
		fetchAndCacheArt(rawURL, cacheKey)
		mediaArt.mu.RLock()
		defer mediaArt.mu.RUnlock()
		if mediaArt.readyKey == cacheKey && len(mediaArt.data) > 0 {
			return fmt.Sprintf("/art?v=%d", mediaArt.version)
		}
		return ""
	}

	go fetchAndCacheArt(rawURL, cacheKey)
	return ""
}

func artHandler(w http.ResponseWriter, r *http.Request) {
	mediaArt.mu.RLock()
	data := mediaArt.data
	ct := mediaArt.contentType
	mediaArt.mu.RUnlock()

	if len(data) == 0 {
		http.NotFound(w, r)
		return
	}
	if ct == "" {
		ct = "image/jpeg"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func readTemperatures() (cpuTemp, gpuTemp float64) {
	temps, err := host.SensorsTemperatures()
	if err == nil {
		for _, t := range temps {
			if t.Temperature <= 0 {
				continue
			}
			key := strings.ToLower(t.SensorKey)
			if cpuTemp == 0 && (strings.Contains(key, "coretemp") || strings.Contains(key, "k10temp") || strings.Contains(key, "tctl") || strings.Contains(key, "package_id")) {
				cpuTemp = t.Temperature
			}
			if gpuTemp == 0 && (strings.Contains(key, "amdgpu") || strings.Contains(key, "edge") || strings.Contains(key, "i915") || strings.Contains(key, "radeon")) {
				gpuTemp = t.Temperature
			}
		}
		if cpuTemp == 0 && len(temps) > 0 && temps[0].Temperature > 0 {
			cpuTemp = temps[0].Temperature
		}
	}

	if gpuTemp == 0 {
		out, err := exec.Command("nvidia-smi", "--query-gpu=temperature.gpu", "--format=csv,noheader,nounits").Output()
		if err == nil {
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			if len(lines) > 0 {
				if val, err := strconv.ParseFloat(strings.TrimSpace(lines[0]), 64); err == nil {
					gpuTemp = val
				}
			}
		}
	}
	return cpuTemp, gpuTemp
}

// readMedia consulta el reproductor activo vía playerctl (MPRIS).
func readMedia() (title, artist, status, artPath string) {
	statusOut, err := exec.Command("playerctl", "status").Output()
	if err != nil {
		return "Sin reproducción", "Conectá un reproductor en tu PC", "Stopped", resolveMediaArt("")
	}
	status = strings.TrimSpace(string(statusOut))

	titleOut, err := exec.Command("playerctl", "metadata", "title").Output()
	if err == nil {
		title = strings.TrimSpace(string(titleOut))
	}
	artistOut, err := exec.Command("playerctl", "metadata", "artist").Output()
	if err == nil {
		artist = strings.TrimSpace(string(artistOut))
	}
	artOut, err := exec.Command("playerctl", "metadata", "mpris:artUrl").Output()
	if err == nil {
		artPath = resolveMediaArt(string(artOut))
	} else {
		artPath = resolveMediaArt("")
	}
	if title == "" {
		title = "Sin título"
	}
	return title, artist, status, artPath
}

// readVolume obtiene el volumen actual (0-100) usando PipeWire (wpctl) o PulseAudio (pactl).
func readVolume() int {
	if _, err := exec.LookPath("wpctl"); err == nil {
		// Salida típica: "Volume: 0.55" o "Volume: 0.55 [MUTED]"
		out, err := exec.Command("wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@").Output()
		if err == nil {
			fields := strings.Fields(string(out))
			if len(fields) >= 2 {
				if val, err := strconv.ParseFloat(fields[1], 64); err == nil {
					vol := int(val * 100)
					if vol > 100 {
						return 100
					}
					if vol < 0 {
						return 0
					}
					return vol
				}
			}
		}
		return 0
	}

	if _, err := exec.LookPath("pactl"); err == nil {
		// Salida típica: "Volume: front-left: 36044 /  55% / -15.58 dB, ..."
		out, err := exec.Command("pactl", "get-sink-volume", "@DEFAULT_SINK@").Output()
		if err == nil {
			for _, field := range strings.Fields(string(out)) {
				if strings.HasSuffix(field, "%") {
					if val, err := strconv.Atoi(strings.TrimSuffix(field, "%")); err == nil {
						if val > 100 {
							return 100
						}
						if val < 0 {
							return 0
						}
						return val
					}
				}
			}
		}
	}
	return 0
}

func setVolume(percent int) {
	if percent < 0 {
		percent = 0
	} else if percent > 100 {
		percent = 100
	}

	if _, err := exec.LookPath("wpctl"); err == nil {
		volArg := fmt.Sprintf("%.2f", float64(percent)/100.0)
		_ = exec.Command("wpctl", "set-volume", "@DEFAULT_AUDIO_SINK@", volArg).Run()
		return
	}

	if _, err := exec.LookPath("pactl"); err == nil {
		_ = exec.Command("pactl", "set-sink-volume", "@DEFAULT_SINK@", fmt.Sprintf("%d%%", percent)).Run()
	}
}

// handleCommand ejecuta la acción enviada desde el celular.
func handleCommand(c Command) {
	switch c.Action {
	case "media":
		switch c.Cmd {
		case "play-pause":
			_ = exec.Command("playerctl", "play-pause").Run()
		case "next":
			_ = exec.Command("playerctl", "next").Run()
		case "prev":
			_ = exec.Command("playerctl", "previous").Run()
		}
	case "volume":
		setVolume(c.Value)
	case "macro":
		executeMacro(c.Cmd)
	}
}

func wsHandler(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("Error al actualizar a WebSocket:", err)
		return
	}
	defer conn.Close()
	log.Println("Celular conectado desde:", r.RemoteAddr)

	// Canales para avisar desconexión o pedir refresco inmediato tras un comando
	done := make(chan struct{})
	refresh := make(chan struct{}, 1)

	// Goroutine lectora: escucha botones/slider enviados desde el celular
	go func() {
		defer close(done)
		for {
			var cmd Command
			if err := conn.ReadJSON(&cmd); err != nil {
				log.Println("Celular desconectado (lectura):", err)
				return
			}
			handleCommand(cmd)
			if cmd.Action == "media" || cmd.Action == "macro" {
				delay := 150 * time.Millisecond
				if cmd.Action == "macro" {
					delay = 250 * time.Millisecond
				}
				go func() {
					time.Sleep(delay)
					select {
					case refresh <- struct{}{}:
					default:
					}
				}()
			}
		}
	}()

	var prevRecv, prevSent uint64
	if ioStart, err := net.IOCounters(false); err == nil && len(ioStart) > 0 {
		prevRecv = ioStart[0].BytesRecv
		prevSent = ioStart[0].BytesSent
	}
	prevTime := time.Now()
	var lastNetDown, lastNetUp float64

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	const bytesToGB = 1024 * 1024 * 1024

	sendMetrics := func(now time.Time) error {
		var m Metrics

		if cpuP, err := cpu.Percent(0, false); err == nil && len(cpuP) > 0 {
			m.CPUPercent = cpuP[0]
		}
		if vm, err := mem.VirtualMemory(); err == nil {
			m.RAMPercent = vm.UsedPercent
			m.RAMUsedGB = float64(vm.Used) / bytesToGB
			m.RAMTotalGB = float64(vm.Total) / bytesToGB
		}
		if d, err := disk.Usage("/"); err == nil {
			m.DiskUsedP = d.UsedPercent
		}

		m.CPUTempC, m.GPUTempC = readTemperatures()
		m.MediaTitle, m.MediaArtist, m.MediaStatus, m.MediaArt = readMedia()
		m.Volume = readVolume()
		m.PCLocked = readPCLocked()
		m.MicMuted = readMicMuted()

		dt := now.Sub(prevTime).Seconds()
		if dt >= 0.5 {
			if ioNow, err := net.IOCounters(false); err == nil && len(ioNow) > 0 {
				if ioNow[0].BytesRecv >= prevRecv {
					lastNetDown = float64(ioNow[0].BytesRecv-prevRecv) / 1024.0 / dt
				}
				if ioNow[0].BytesSent >= prevSent {
					lastNetUp = float64(ioNow[0].BytesSent-prevSent) / 1024.0 / dt
				}
				prevRecv = ioNow[0].BytesRecv
				prevSent = ioNow[0].BytesSent
			}
			prevTime = now
		}
		m.NetDownKBs = lastNetDown
		m.NetUpKBs = lastNetUp

		return conn.WriteJSON(m)
	}

	for {
		select {
		case <-done:
			return
		case now := <-ticker.C:
			if err := sendMetrics(now); err != nil {
				log.Println("Celular desconectado (escritura):", err)
				return
			}
		case <-refresh:
			if err := sendMetrics(time.Now()); err != nil {
				log.Println("Celular desconectado (escritura):", err)
				return
			}
		}
	}
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func main() {
	loadConfig("config.json")

	http.HandleFunc("/ws", wsHandler)
	http.HandleFunc("/art", artHandler)

	fs := noCache(http.FileServer(http.Dir("./ui")))
	http.Handle("/", fs)

	port := strings.TrimPrefix(strings.TrimSpace(os.Getenv("PORT")), ":")
	if port == "" {
		port = "8765"
	}
	addr := ":" + port
	log.Println("Agente corriendo en http://localhost" + addr)
	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatal("Error fatal del servidor:", err)
	}
}
