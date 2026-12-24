# --- ETAPA 1: Compilación ---
# Usamos la imagen oficial de Go sobre Alpine Linux (muy liviana)
FROM golang:1.22-alpine AS builder

# Directorio de trabajo dentro del contenedor
WORKDIR /app

# Copiamos el código fuente de la carpeta agent/
COPY agent/ ./agent/

WORKDIR /app/agent

# Inicializamos el módulo si no existe aún y descargamos las dependencias
RUN if [ ! -f go.mod ]; then go mod init pc-gadget/agent; fi \
    && go mod tidy

# Compilamos un binario estático para Linux (sin dependencias dinámicas del sistema)
# CGO_ENABLED=0 garantiza que el binario corra en cualquier distro Linux (Arch, Fedora, Ubuntu)
RUN CGO_ENABLED=0 GOOS=linux go build -o /app/pc-gadget-agent . && chmod +x /app/pc-gadget-agent

# --- ETAPA 2: Exportación ---
# "scratch" es una imagen completamente vacía. Solo contiene nuestro binario final.
FROM scratch AS exporter
COPY --from=builder /app/pc-gadget-agent /pc-gadget-agent
