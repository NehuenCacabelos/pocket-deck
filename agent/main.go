package main

import (
	"log"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/mem"
)

// Metrics define la estructura JSON que recibirá el celular.
// Los tags `json:"..."` indican el nombre exacto de la clave en el JSON.
type Metrics struct {
	CPUPercent float64 `json:"cpu_percent"`
	RAMPercent float64 `json:"ram_percent"`
	RAMUsedGB  float64 `json:"ram_used_gb"`
	RAMTotalGB float64 `json:"ram_total_gb"`
}

// Upgrader convierte una petición HTTP normal en una conexión WebSocket.
var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		// Permitimos conexiones desde localhost (nuestro túnel adb reverse)
		return true
	},
}

// getMetrics recolecta los datos del sistema usando gopsutil.
func getMetrics() (Metrics, error) {
	// cpu.Percent(0, false) devuelve el promedio total desde la última llamada (no bloquea).
	cpuPercents, err := cpu.Percent(0, false)
	if err != nil {
		return Metrics{}, err
	}

	var cpuVal float64
	if len(cpuPercents) > 0 {
		cpuVal = cpuPercents[0]
	}

	// mem.VirtualMemory() lee /proc/meminfo en Linux.
	vmStat, err := mem.VirtualMemory()
	if err != nil {
		return Metrics{}, err
	}

	const bytesToGB = 1024 * 1024 * 1024

	return Metrics{
		CPUPercent: cpuVal,
		RAMPercent: vmStat.UsedPercent,
		RAMUsedGB:  float64(vmStat.Used) / bytesToGB,
		RAMTotalGB: float64(vmStat.Total) / bytesToGB,
	}, nil
}

// wsHandler maneja cada cliente (celular) que se conecta a /ws.
func wsHandler(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Println("Error al actualizar a WebSocket:", err)
		return
	}
	// defer garantiza que la conexión se cierre cuando la función termine.
	defer conn.Close()

	log.Println("Celular conectado desde:", r.RemoteAddr)

	// Dispara un evento cada 1 segundo.
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		metrics, err := getMetrics()
		if err != nil {
			log.Println("Error leyendo métricas:", err)
			continue
		}

		// WriteJSON serializa la struct a JSON y la envía por el WebSocket.
		if err := conn.WriteJSON(metrics); err != nil {
			log.Println("Celular desconectado:", err)
			break
		}
	}
}

func main() {
	// 1. Endpoint WebSocket para las métricas en tiempo real
	http.HandleFunc("/ws", wsHandler)

	// 2. Servidor de archivos estáticos para nuestra interfaz (../ui)
	fs := http.FileServer(http.Dir("../ui"))
	http.Handle("/", fs)

	port := ":8765"
	log.Println("Agente corriendo en http://localhost" + port)
	if err := http.ListenAndServe(port, nil); err != nil {
		log.Fatal("Error fatal del servidor:", err)
	}
}
