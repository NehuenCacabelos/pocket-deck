package main

import (
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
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

	// Estado multimedia
	MediaTitle  string `json:"media_title"`
	MediaArtist string `json:"media_artist"`
	MediaStatus string `json:"media_status"` // "Playing", "Paused", "Stopped"
	Volume      int    `json:"volume"`
}

// Command es lo que el celular le envía a la PC cuando tocás un botón.
type Command struct {
	Action string `json:"action"` // "media" | "volume"
	Cmd    string `json:"cmd"`    // "play-pause" | "next" | "prev"
	Value  int    `json:"value"`  // 0..100 para volumen
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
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
func readMedia() (title, artist, status string) {
	statusOut, err := exec.Command("playerctl", "status").Output()
	if err != nil {
		return "Sin reproducción", "Conectá un reproductor en tu PC", "Stopped"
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
	if title == "" {
		title = "Sin título"
	}
	return title, artist, status
}

// readVolume obtiene el volumen actual (0-100) usando PipeWire (wpctl).
func readVolume() int {
	// Salida típica: "Volume: 0.55" o "Volume: 0.55 [MUTED]"
	out, err := exec.Command("wpctl", "get-volume", "@DEFAULT_AUDIO_SINK@").Output()
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(out))
	if len(fields) >= 2 {
		if val, err := strconv.ParseFloat(fields[1], 64); err == nil {
			return int(val * 100)
		}
	}
	return 0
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
		if c.Value < 0 {
			c.Value = 0
		} else if c.Value > 100 {
			c.Value = 100
		}
		volArg := fmt.Sprintf("%.2f", float64(c.Value)/100.0)
		_ = exec.Command("wpctl", "set-volume", "@DEFAULT_AUDIO_SINK@", volArg).Run()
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

	// Canal para avisar al bucle principal si el celular se desconectó
	done := make(chan struct{})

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
		}
	}()

	var prevRecv, prevSent uint64
	if ioStart, err := net.IOCounters(false); err == nil && len(ioStart) > 0 {
		prevRecv = ioStart[0].BytesRecv
		prevSent = ioStart[0].BytesSent
	}
	prevTime := time.Now()

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	const bytesToGB = 1024 * 1024 * 1024

	for {
		select {
		case <-done:
			return
		case now := <-ticker.C:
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
			m.MediaTitle, m.MediaArtist, m.MediaStatus = readMedia()
			m.Volume = readVolume()

			dt := now.Sub(prevTime).Seconds()
			if dt > 0 {
				if ioNow, err := net.IOCounters(false); err == nil && len(ioNow) > 0 {
					if ioNow[0].BytesRecv >= prevRecv {
						m.NetDownKBs = float64(ioNow[0].BytesRecv-prevRecv) / 1024.0 / dt
					}
					if ioNow[0].BytesSent >= prevSent {
						m.NetUpKBs = float64(ioNow[0].BytesSent-prevSent) / 1024.0 / dt
					}
					prevRecv = ioNow[0].BytesRecv
					prevSent = ioNow[0].BytesSent
				}
			}
			prevTime = now

			if err := conn.WriteJSON(m); err != nil {
				log.Println("Celular desconectado (escritura):", err)
				return
			}
		}
	}
}

func main() {
	http.HandleFunc("/ws", wsHandler)

	fs := http.FileServer(http.Dir("./ui"))
	http.Handle("/", fs)

	port := ":8765"
	log.Println("Agente corriendo en http://localhost" + port)
	if err := http.ListenAndServe(port, nil); err != nil {
		log.Fatal("Error fatal del servidor:", err)
	}
}
