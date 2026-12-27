#!/usr/bin/env bash
set -euo pipefail

# Ir a la raíz del proyecto (un nivel arriba de device-setup/)
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

PORT="${PORT:-8765}"
export PORT

echo "[1/4] Verificando permisos del binario..."
chmod +x ./bin/pc-gadget-agent

echo "[2/4] Esperando conexión USB del celular..."
adb wait-for-device

echo "[3/4] Configurando túnel USB (puerto ${PORT}) y pantalla..."
adb reverse "tcp:${PORT}" "tcp:${PORT}"
adb shell svc power stayon usb
adb shell settings put system screen_off_timeout 2147483647 || adb shell settings put system screen_off_timeout 1800000
adb shell settings put system screen_brightness_mode 0
adb shell settings put system screen_brightness 180

echo "[4/4] Iniciando agente Pocket Deck..."
exec ./bin/pc-gadget-agent
