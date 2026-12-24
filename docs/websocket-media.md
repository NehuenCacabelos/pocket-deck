# Documentación Técnica: WebSocket Bidireccional y Panel Multimedia

Este documento explica cómo funciona el WebSocket en **Pocket Deck**, qué cambios se hicieron en el agente en Go y en la interfaz web para activar el panel **MEDIA** (Spotify y otros reproductores), y qué dependencias del sistema (`playerctl` y `wpctl`) necesita cualquier persona que use este repositorio.

---

## 1. ¿Qué es un WebSocket y por qué lo usamos acá?

En HTTP tradicional, la comunicación siempre sigue el modelo **petición → respuesta** iniciado por el cliente: el navegador pide un recurso, el servidor responde y la transacción termina. Si quisiéramos actualizar métricas cada segundo y controlar música con HTTP puro, el celular tendría que abrir peticiones repetitivas todo el tiempo (*polling*), sumando latencia y sobrecarga de cabeceras.

Un **WebSocket** (`ws://` o `wss://`) resuelve esto en dos pasos:

1. **Handshake inicial sobre HTTP (`Upgrade`):** el navegador envía una petición HTTP normal a `/ws` con las cabeceras `Connection: Upgrade` y `Upgrade: websocket`. El servidor Go responde con `101 Switching Protocols` usando `gorilla/websocket`.
2. **Canal TCP persistente y full-duplex:** a partir de ese instante, la misma conexión TCP queda abierta y **ambos extremos pueden enviar y recibir mensajes en cualquier momento de forma simultánea**, con un encabezado binario mínimo por trama (*frame*).

En Pocket Deck esto encaja especialmente bien porque:
- El celular conectado (un **Galaxy A03 Core** de 2 GB de RAM) mantiene **una sola conexión persistente** (`/ws`) para todo: telemetría del sistema + estado de reproducción + envío de comandos táctiles.
- Todo viaja por el mismo túnel USB `adb reverse tcp:8765 tcp:8765`, sin abrir puertos extra ni configurar Wi-Fi.
- Cuando tocás *Play/Pausa*, *Siguiente* o movés el volumen, el JSON sale en milisegundos hacia Go sin esperar al siguiente ciclo de 1 segundo.

---

## 2. Cómo funciona el WebSocket bidireccional en Pocket Deck

Originalmente, `/ws` era **unidireccional** (solo **PC → Celular**): el agente leía sensores cada 1 segundo y hacía `conn.WriteJSON(m)`.

Ahora el mismo endpoint `/ws` funciona de manera **bidireccional (full-duplex)**:

- **PC → Celular (cada 1 segundo):** el agente envía la estructura `Metrics`, que además de CPU, RAM, temperaturas, red y disco ahora incluye `media_title`, `media_artist`, `media_status` y `volume`.
- **Celular → PC (al instante, bajo demanda):** cuando tocás un botón multimedia o movés el slider de volumen, el navegador envía un JSON `Command` usando `socket.send(...)`.

```mermaid
sequenceDiagram
    participant Phone as Celular (ui/app.js)
    participant ADB as Túnel USB (adb reverse :8765)
    participant Go as Agente Go (agent/main.go)
    participant Linux as Linux (playerctl / wpctl / gopsutil)

    Phone->>ADB: HTTP GET /ws (Upgrade: websocket)
    ADB->>Go: Reenvía handshake
    Go-->>Phone: 101 Switching Protocols (conexión full-duplex abierta)

    par Bucle escritor (cada 1s)
        loop Cada 1 segundo
            Go->>Linux: Lee CPU, RAM, temps, red, disco + playerctl + wpctl
            Linux-->>Go: Estado actual
            Go-->>Phone: JSON Metrics (métricas + canción + volumen)
            Phone->>Phone: Actualiza gauges, título, artista y slider
        end
    and Goroutine lectora (tiempo real)
        Phone->>Go: JSON Command {"action":"media","cmd":"next"}
        Go->>Linux: exec("playerctl", "next")
        Phone->>Go: JSON Command {"action":"volume","value":65}
        Go->>Linux: exec("wpctl", "set-volume", "@DEFAULT_AUDIO_SINK@", "0.65")
    end
```

---

## 3. Protocolo de mensajes JSON

### Servidor → Celular (`Metrics`)

Enviado cada 1 segundo por `wsHandler` en [`agent/main.go`](../agent/main.go):

```json
{
  "cpu_percent": 18.4,
  "ram_percent": 42.1,
  "ram_used_gb": 6.7,
  "ram_total_gb": 16.0,
  "cpu_temp_c": 51,
  "gpu_temp_c": 44,
  "net_down_kbs": 120.5,
  "net_up_kbs": 18.2,
  "disk_percent": 61.3,
  "media_title": "Bohemian Rhapsody",
  "media_artist": "Queen",
  "media_status": "Playing",
  "volume": 55
}
```

| Campo nuevo | Tipo | Descripción |
| :--- | :--- | :--- |
| `media_title` | `string` | Título de la pista actual (o `"Sin reproducción"` / `"Sin título"`). |
| `media_artist` | `string` | Artista de la pista actual. |
| `media_status` | `string` | Estado del reproductor: `"Playing"`, `"Paused"` o `"Stopped"`. |
| `volume` | `int` | Volumen actual del sistema en porcentaje (`0` a `100`). |

### Celular → Servidor (`Command`)

Enviado desde [`ui/app.js`](../ui/app.js) cada vez que el usuario interactúa con la pantalla **MEDIA**:

- **Controles de reproducción (`action: "media"`):**

```json
{ "action": "media", "cmd": "play-pause" }
{ "action": "media", "cmd": "next" }
{ "action": "media", "cmd": "prev" }
```

- **Control de volumen (`action: "volume"`):**

```json
{ "action": "volume", "value": 70 }
```

---

## 4. Arquitectura interna en el backend (`agent/main.go`)

### Concurrencia: 1 goroutine lectora + bucle escritor con `select`

En `gorilla/websocket`, una conexión `*websocket.Conn` soporta de forma segura **un lector concurrente y un escritor concurrente**. Por eso `wsHandler` divide el trabajo en dos flujos independientes:

1. **Goroutine lectora (`conn.ReadJSON(&cmd)`):**
   - Queda escuchando en un bucle infinito cualquier JSON entrante desde el celular.
   - Al ser bloqueante, correrla en una goroutine separada evita congelar el envío de métricas y permite ejecutar `handleCommand(cmd)` de inmediato.
   - Cuando el celular cierra la pestaña o se desconecta el USB, `ReadJSON` devuelve un error y ejecuta `defer close(done)`.
2. **Bucle principal escritor (`select`):**
   - Escucha simultáneamente dos canales: `<-done` (señal de desconexión) y `<-ticker.C` (pulso cada 1 segundo).
   - Si `done` se cierra, el handler termina limpiamente (`return`), libera el `ticker` y cierra la conexión sin dejar goroutines colgadas.
   - En cada tick recolecta hardware + `readMedia()` + `readVolume()` y envía la struct `Metrics` con `conn.WriteJSON(m)`.

### Lectura y control multimedia (`playerctl` + MPRIS)

- **`readMedia()`** consulta a `playerctl` en tres llamadas simples:
  - `playerctl status` → obtiene `"Playing"`, `"Paused"` o error si no hay reproductores abiertos (en ese caso devuelve `"Sin reproducción"` y `"Stopped"`).
  - `playerctl metadata title` y `playerctl metadata artist` → leen título y artista del reproductor activo.
- **`handleCommand()`** traduce los botones del frontend a comandos de `playerctl`:
  - `"play-pause"` → `playerctl play-pause`
  - `"next"` → `playerctl next`
  - `"prev"` → `playerctl previous`

### Lectura y ajuste de volumen (`wpctl` / PipeWire)

- **`readVolume()`** ejecuta `wpctl get-volume @DEFAULT_AUDIO_SINK@`, cuya salida típica es `Volume: 0.55` (o `Volume: 0.55 [MUTED]`), toma el segundo campo decimal y lo convierte a entero `0..100`.
- **`handleCommand()`** acota el valor recibido entre `0` y `100` (protección contra valores inválidos o mayores al 100%), lo formatea a decimal (`0.00` a `1.00`) y ejecuta `wpctl set-volume @DEFAULT_AUDIO_SINK@ <valor>`.

---

## 5. Cambios en el frontend (`ui/app.js`)

1. **Referencia persistente al socket (`let socket = null`):** permite reutilizar la conexión abierta desde cualquier evento de la interfaz mediante `sendCommand(payload)`, que verifica `socket && socket.readyState === WebSocket.OPEN` antes de serializar y enviar el JSON.
2. **Actualización de metadatos y volumen:** dentro de `socket.onmessage`, además de actualizar los gauges de CPU/RAM y la fila de sensores, se actualizan `#track-title`, `#track-artist`, `#vol-slider` y `#vol-val`.
3. **Botones táctiles (`[data-media]`):** cada botón (*Anterior*, *Play/Pausa*, *Siguiente*) envía `{ action: "media", cmd: btn.dataset.media }`.
4. **Protección del slider táctil (`isDraggingVolume`):** como el servidor envía el volumen actual cada 1 segundo, si el usuario está arrastrando el slider con el dedo, una actualización entrante podría hacer que la perilla "salte" hacia atrás. Con los eventos `pointerdown` (`isDraggingVolume = true`) y `pointerup` (`isDraggingVolume = false`), la UI ignora temporalmente el valor que llega desde el servidor mientras se desliza el dedo.

---

## 6. Dependencias del sistema: `playerctl` y `wpctl`

### ¿Qué es `playerctl` y cómo se conecta con Spotify?

En Linux, reproductores como **Spotify** (nativo, Flatpak o web), **Firefox**, **Chrome/Brave** (YouTube, YouTube Music), **VLC** y **Rhythmbox** exponen una interfaz estándar sobre **D-Bus** llamada **MPRIS** (*Media Player Remote Interfacing Specification*).

**`playerctl`** es una herramienta de línea de comandos que habla directamente con MPRIS. Nuestro agente en Go la usa como puente para leer qué está sonando y enviar acciones (`play-pause`, `next`, `previous`) sin tener que implementar el protocolo D-Bus a mano.

### ¿Quien clone este repositorio también tiene que instalar `playerctl`?

**Sí, si quiere usar el panel MEDIA.**

Aunque el agente en Go se compila como un binario estático (`CGO_ENABLED=0`), **`playerctl` no está embebido dentro del binario `pc-gadget-agent`**: el agente ejecuta el comando `playerctl` del sistema operativo en tiempo de ejecución (`exec.Command("playerctl", ...)`).

- **Si `playerctl` está instalado:** el panel **MEDIA** detecta Spotify u otro reproductor MPRIS y los botones funcionan.
- **Si `playerctl` NO está instalado:** el agente **no se rompe ni falla al iniciar**; el panel **SISTEMA** (CPU, RAM, temperaturas, red y disco) funciona igual, y el panel **MEDIA** simplemente mostrará *"Sin reproducción"*.

Comandos de instalación según la distribución Linux:

```bash
# Fedora / RHEL
sudo dnf install playerctl

# Ubuntu / Debian / Linux Mint
sudo apt install playerctl

# Arch Linux / Manjaro
sudo pacman -S playerctl
```

### Nota sobre el volumen (`wpctl`)

El control de volumen usa **`wpctl`** (parte de **WirePlumber / PipeWire**), que ya viene preinstalado en distribuciones modernas como Fedora, Ubuntu 22.10+ y Arch con PipeWire. Si alguien usa una distro más antigua basada únicamente en PulseAudio sin PipeWire, el slider de volumen no ajustará el audio salvo que se reemplace `wpctl` por `pactl` en `agent/main.go`.

---

## 7. Cómo recompilar el binario tras estos cambios

Como el proyecto compila el binario estático en Go mediante Docker (sin necesitar Go instalado en la PC), después de modificar `agent/main.go` hay que regenerar `./bin/pc-gadget-agent`:

```bash
DOCKER_BUILDKIT=1 docker build --output type=local,dest=./bin .
```

Luego iniciás el entorno normalmente con:

```bash
./device-setup/start.sh
```
