# Pocket Deck

Panel de monitoreo y deck táctil para Linux usando un celular viejo conectado por USB.

![Go 1.22](https://img.shields.io/badge/Go-1.22-00ADD8?style=flat-square&logo=go&logoColor=white)
![Vanilla JS](https://img.shields.io/badge/UI-HTML%20%2F%20CSS%20%2F%20JS-F7DF1E?style=flat-square&logo=javascript&logoColor=black)
![WebSockets](https://img.shields.io/badge/WebSocket-realtime-58a6ff?style=flat-square)
![ADB USB](https://img.shields.io/badge/Conexi%C3%B3n-ADB%20USB-3DDC84?style=flat-square&logo=android&logoColor=black)
![Docker](https://img.shields.io/badge/Build-Docker-2496ED?style=flat-square&logo=docker&logoColor=white)

---

## De qué se trata

Creé este repositorio porque tenía un **Samsung Galaxy A03 Core** (2 GB de RAM) guardado sin uso y quise convertirlo en una pantallita secundaria para mi PC con Linux: algo para ver CPU, RAM, temperaturas, red y disco a la vista, y más adelante controlar música y disparar atajos rápidos.

No quería instalar una app pesada en Android ni depender del Wi-Fi o de que cambie la IP de la red local. Por eso todo corre como una página web liviana servida desde la propia PC y conectada por el mismo cable USB que mantiene el celular cargado.

---

## Cómo funciona

El proyecto se divide en tres partes:

1. **Un agente en Go (`agent/`)** que corre en la PC en el puerto `8765`, lee las métricas del hardware cada segundo y sirve la interfaz web.
2. **Un túnel USB con `adb reverse`** que mapea el puerto `8765` de la PC directamente al `localhost:8765` del celular.
3. **La interfaz web (`ui/`)** abierta en el navegador del teléfono en modo pantalla completa horizontal (`manifest.json`), que recibe los datos por WebSocket.

```mermaid
flowchart LR
    subgraph PC["PC con Linux"]
        HW["Hardware / Sensores\n(gopsutil + hwmon / nvidia-smi)"]
        MEDIA["Audio / Multimedia\n(playerctl MPRIS + wpctl)"]
        AGENT["Agente Go\npc-gadget-agent (:8765)"]
        UI_FILES["Archivos estaticos\n(/ui)"]

        HW -->|"Cada 1s"| AGENT
        MEDIA <-->|"Estado + Comandos"| AGENT
        UI_FILES -->|"HTTP"| AGENT
    end

    subgraph USB["Cable USB (Datos + Carga)"]
        ADB["adb reverse\ntcp:8765 -> tcp:8765"]
    end

    subgraph PHONE["Celular Android"]
        PWA["Navegador / PWA\nhttp://localhost:8765"]
        SCREENS["Carrusel tactil\nSistema | Media | Macros"]
        PWA --> SCREENS
    end

    AGENT <-->|"HTTP + WebSocket (/ws)"| ADB
    ADB <-->|"localhost:8765"| PWA
```

### Flujo de datos en tiempo real

Cuando abrís `http://localhost:8765` en el celular, el agente entrega los archivos estáticos y la página abre una conexión WebSocket **bidireccional** en `/ws`. A partir de ese momento:

- **PC → Celular (cada 1s):** el agente envía un JSON con las métricas del sistema, la canción actual (`playerctl`) y el volumen (`wpctl`).
- **Celular → PC (al instante):** al tocar los controles multimedia o mover el slider de volumen, el navegador envía un comando JSON por el mismo WebSocket que el agente ejecuta en el acto.

Si el cable se desconecta o el agente se reinicia, la interfaz intenta reconectar sola cada 2 segundos.

```mermaid
sequenceDiagram
    participant Phone as Celular (Navegador/PWA)
    participant ADB as Tunel USB (adb reverse)
    participant Agent as Agente Go (:8765)
    participant Linux as Sistema Linux

    Phone->>ADB: GET /
    ADB->>Agent: Reenvia peticion HTTP
    Agent-->>Phone: index.html, style.css, app.js, manifest.json

    Phone->>ADB: Upgrade WebSocket (/ws)
    ADB->>Agent: Conexion full-duplex abierta

    loop Cada 1 segundo (PC -> Celular)
        Agent->>Linux: Lee CPU, RAM, disco, red, temps, playerctl y wpctl
        Linux-->>Agent: Valores actuales
        Agent-->>Phone: JSON con metricas, cancion y volumen
        Phone->>Phone: Actualiza relojes SVG, barras y panel MEDIA
    end

    Phone->>Agent: JSON Command (play-pause / next / prev / volume)
    Agent->>Linux: Ejecuta playerctl o wpctl

    Note over Phone,Agent: Si se pierde la conexion, el cliente reintenta cada 2s
```

---

## Pantallas de la interfaz

La interfaz es un carrusel horizontal (`scroll-snap-type: x mandatory`) que se navega deslizando con el dedo o tocando los puntitos de abajo. Está ajustada a `100dvh` y usa [`ui/manifest.json`](./ui/manifest.json) (`display: fullscreen`, `orientation: landscape`) para poder agregarla a la pantalla de inicio de Android y ocultar la barra del navegador.

| Pantalla | Qué muestra | Estado |
| :--- | :--- | :---: |
| **SISTEMA** | Relojes circulares SVG y barras para **CPU** y **RAM** (con GB usados/totales y cambio de color a amarillo desde 65% y rojo desde 85%), estado del WebSocket, y fila inferior con **TEMP CPU**, **TEMP GPU**, **RED ↓ / ↑** y **DISCO**. | Funcionando |
| **MEDIA** | Reproductor conectado vía **MPRIS (`playerctl`)** con título, artista, controles (*Anterior*, *Play/Pausa*, *Siguiente*) y slider de volumen del sistema (**PipeWire / `wpctl`**). | Funcionando |
| **MACROS** | Grilla `2×2` de botones táctiles para **Bloquear PC**, **Mute Mic**, **Terminal** y **Captura**. | Solo UI |

```mermaid
flowchart LR
    P1["1. SISTEMA\nCPU · RAM · Temps\nRed · Disco"]
    P2["2. MEDIA\nControles MPRIS\nVolumen"]
    P3["3. MACROS\nBloquear · Mute Mic\nTerminal · Captura"]

    P1 <-->|"Swipe / Dots"| P2
    P2 <-->|"Swipe / Dots"| P3
```

---

## Por qué lo armé así

- **Go en vez de Python:** quería un único binario estático (`CGO_ENABLED=0`) que no dependa de entornos virtuales ni librerías en el sistema y consuma poca RAM en segundo plano. Usa `gorilla/websocket` para el socket, `gopsutil/v3` para las métricas y `http.FileServer` para servir `/ui` desde el mismo proceso. Para temperaturas lee `hwmon` y hace fallback a `nvidia-smi` en placas NVIDIA.
- **Compilación con Docker:** armé un [`Dockerfile`](./Dockerfile) multi-stage (`golang:1.22-alpine` → `scratch`) para compilar y exportar el binario a `./bin` sin tener que instalar Go en la PC.
- **HTML, CSS y JS puros:** el A03 Core tiene 2 GB de RAM, así que descarté frameworks y bundlers para que la página cargue rápido y no trabe el navegador.
- **USB con ADB en vez de Wi-Fi:** con `adb reverse tcp:8765 tcp:8765` el tráfico viaja por el cable, no tengo que fijar IPs ni pelear con el firewall, y de paso uso `adb` para dejar la pantalla encendida (`svc power stayon usb`) con brillo manual fijo para que no se atenúe.

---

## Estructura del proyecto

```text
pocket-deck/
├── agent/              # Agente en Go (servidor HTTP, WebSocket /ws y lectura de sensores)
│   └── main.go
├── ui/                 # Interfaz web en HTML/CSS/JS puro + manifest.json fullscreen
│   ├── index.html
│   ├── style.css
│   ├── app.js
│   └── manifest.json
├── device-setup/       # Script para levantar el tunel USB, configurar la pantalla y correr el agente
│   └── start.sh
├── bin/                # Binario estatico compilado desde Docker (pc-gadget-agent)
├── docs/               # Documentación técnica (WebSocket, multimedia, instalación y troubleshooting)
│   └── websocket-media.md
└── Dockerfile          # Build multi-stage para generar el binario sin instalar Go
```

---

## Requisitos del sistema

- **ADB (`android-tools`)** para el túnel USB (`adb reverse`).
- **Docker** para compilar el binario estático en `./bin/pc-gadget-agent` sin instalar Go.
- **`playerctl`** (**requerido para el panel MEDIA**): el binario de Go ejecuta `playerctl` del sistema para leer metadatos y controlar reproductores MPRIS (Spotify, Firefox, Chrome, VLC, etc.). Cualquier persona que clone este repositorio necesita instalarlo si quiere usar el panel multimedia (`sudo dnf install playerctl`, `sudo apt install playerctl` o `sudo pacman -S playerctl`). Sin `playerctl`, el panel **SISTEMA** sigue funcionando normalmente.
- **`wpctl` (WirePlumber / PipeWire)** para el control de volumen del sistema (preinstalado en la mayoría de distros Linux modernas).

---

## Qué funciona y qué falta

- [x] Agente estático en Go sirviendo la UI y comunicándose por WebSocket bidireccional (`/ws`)
- [x] Compilación reproducible con Docker multi-stage
- [x] Pantalla **SISTEMA** completa con métricas reales (CPU, RAM, temperaturas, red y disco)
- [x] Carrusel táctil, modo PWA fullscreen horizontal y script de arranque USB (`device-setup/start.sh`)
- [x] Conectar la pantalla **MEDIA** con MPRIS (`playerctl`) y el volumen del sistema (`wpctl`)
- [ ] Implementar los comandos de la pantalla **MACROS** en el backend
- [ ] Terminar la guía técnica de instalación, arranque automático con `systemd --user` y troubleshooting en `/docs`

---

## Cómo levantarlo y detalles técnicos

Este `README` es solo el resumen de la idea y de cómo funciona el proyecto.

- **Arquitectura del WebSocket bidireccional, panel multimedia y `playerctl`:** ver [`docs/websocket-media.md`](./docs/websocket-media.md).
- Próximamente en `/docs`: pasos completos de instalación, servicio `systemd --user` y troubleshooting (permisos de ADB, binario de Docker, atenuación de pantalla, etc.).
