package main

import (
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

			// Sensores comunes de CPU (Intel/AMD)
			if cpuTemp == 0 && (strings.Contains(key, "coretemp") || strings.Contains(key, "k10temp") || strings.Contains(key, "tctl") || strings.Contains(key, "package_id")) {
				cpuTemp = t.Temperature
			}
			// Sensores comunes de GPU (AMD/Intel)
			if gpuTemp == 0 && (strings.Contains(key, "amdgpu") || strings.Contains(key, "edge") || strings.Contains(key, "i915") || strings.Contains(key, "radeon")) {
				gpuTemp = t.Temperature
			}
		}

		// Fallback simple para CPU si el sensor tiene otro nombre en tu placa madre
		if cpuTemp == 0 && len(temps) > 0 && temps[0].Temperature > 0 {
			cpuTemp = temps[0].Temperature
		}
	}

	// Fallback para placas NVIDIA (requiere nvidia-smi en el sistema)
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

func wsHandler(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("Error al actualizar a WebSocket:", err)
		return
	}
	defer conn.Close()
	log.Println("Celular conectado desde:", r.RemoteAddr)

	// Captura inicial de bytes de red para calcular el delta por segundo
	var prevRecv, prevSent uint64
	if ioStart, err := net.IOCounters(false); err == nil && len(ioStart) > 0 {
		prevRecv = ioStart[0].BytesRecv
		prevSent = ioStart[0].BytesSent
	}
	prevTime := time.Now()

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	const bytesToGB = 1024 * 1024 * 1024

	for now := range ticker.C {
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

		// Velocidad de red en KB/s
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
			log.Println("Celular desconectado:", err)
			break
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
