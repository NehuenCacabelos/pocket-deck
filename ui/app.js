const cpuVal = document.getElementById("cpu-val");
const cpuBar = document.getElementById("cpu-bar");
const cpuRing = document.getElementById("cpu-ring");

const ramVal = document.getElementById("ram-val");
const ramSub = document.getElementById("ram-sub");
const ramBar = document.getElementById("ram-bar");
const ramRing = document.getElementById("ram-ring");

const tempCpuVal = document.getElementById("temp-cpu-val");
const tempGpuVal = document.getElementById("temp-gpu-val");
const netVal = document.getElementById("net-val");
const diskVal = document.getElementById("disk-val");

const trackTitle = document.getElementById("track-title");
const trackArtist = document.getElementById("track-artist");
const albumArt = document.getElementById("album-art");
const albumArtImg = document.getElementById("album-art-img");
const playPauseBtn = document.getElementById("play-pause-btn");
const macroLockBtn = document.getElementById("macro-lock-btn");
const macroMicBtn = document.getElementById("macro-mic-btn");
const volSlider = document.getElementById("vol-slider");
const volVal = document.getElementById("vol-val");

const wsStatus = document.getElementById("ws-status");
const wsLabel = document.getElementById("ws-label");

const CIRCUMFERENCE = 2 * Math.PI * 52;
const PLAY_ICON = '<svg viewBox="0 0 24 24" fill="currentColor"><path d="M8 5v14l11-7z"/></svg>';
const PAUSE_ICON = '<svg viewBox="0 0 24 24" fill="currentColor"><path d="M6 5h4v14H6zm8 0h4v14h-4z"/></svg>';
const LOCK_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>';
const UNLOCK_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 9.9-1"/></svg>';
const MIC_ON_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M12 1a3 3 0 0 0-3 3v8a3 3 0 0 0 6 0V4a3 3 0 0 0-3-3z"/><path d="M19 10v2a7 7 0 0 1-14 0v-2"/><line x1="12" y1="19" x2="12" y2="23"/></svg>';
const MIC_OFF_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><line x1="1" y1="1" x2="23" y2="23"/><path d="M9 9v3a3 3 0 0 0 5.12 2.12M15 9.34V4a3 3 0 0 0-5.94-.6"/><path d="M17 16.95A7 7 0 0 1 5 12v-2m14 0v2a7 7 0 0 1-.11 1.23"/><line x1="12" y1="19" x2="12" y2="23"/></svg>';

let socket = null;
let isDraggingVolume = false;
let lastPlayingState = null;
let lastLockedState = null;
let lastMicMutedState = null;
let currentArtUrl = "";

albumArtImg.addEventListener("load", () => {
  if (albumArtImg.getAttribute("src")) {
    albumArtImg.hidden = false;
    albumArt.classList.add("has-art");
  }
});

albumArtImg.addEventListener("error", () => {
  albumArtImg.hidden = true;
  albumArt.classList.remove("has-art");
});

function updatePlayPauseIcon(isPlaying) {
  if (lastPlayingState === isPlaying) return;
  lastPlayingState = isPlaying;
  playPauseBtn.innerHTML = isPlaying ? PAUSE_ICON : PLAY_ICON;
  playPauseBtn.setAttribute("aria-label", isPlaying ? "Pausar" : "Reproducir");
}

function updateAlbumArt(artUrl) {
  const nextUrl = artUrl || "";
  if (nextUrl === currentArtUrl) return;
  currentArtUrl = nextUrl;

  if (nextUrl) {
    albumArtImg.src = nextUrl;
  } else {
    albumArtImg.hidden = true;
    albumArt.classList.remove("has-art");
    albumArtImg.removeAttribute("src");
  }
}

function updateLockButton(isLocked) {
  if (!macroLockBtn || lastLockedState === isLocked) return;
  lastLockedState = isLocked;
  macroLockBtn.dataset.macro = isLocked ? "wake" : "lock";
  macroLockBtn.classList.toggle("state-warn", isLocked);
  macroLockBtn.innerHTML = isLocked
    ? `${UNLOCK_ICON}<span>Despertar PC</span>`
    : `${LOCK_ICON}<span>Bloquear PC</span>`;
}

function updateMicButton(isMuted) {
  if (!macroMicBtn || lastMicMutedState === isMuted) return;
  lastMicMutedState = isMuted;
  macroMicBtn.classList.toggle("state-danger", isMuted);
  macroMicBtn.innerHTML = isMuted
    ? `${MIC_OFF_ICON}<span>Mic Silenciado</span>`
    : `${MIC_ON_ICON}<span>Mute Mic</span>`;
}

function getColor(percent) {
  if (percent >= 85) return "#f85149";
  if (percent >= 65) return "#d29922";
  return "#58a6ff";
}

function updateGauge(ringEl, barEl, percent) {
  const offset = CIRCUMFERENCE - (percent / 100) * CIRCUMFERENCE;
  const color = getColor(percent);
  ringEl.style.strokeDashoffset = offset;
  ringEl.style.stroke = color;
  barEl.style.width = `${percent}%`;
  barEl.style.background = color;
}

function formatSpeed(kbs) {
  if (kbs >= 1024) return `${(kbs / 1024).toFixed(1)}M`;
  return `${Math.round(kbs)}K`;
}

function sendCommand(payload) {
  if (socket && socket.readyState === WebSocket.OPEN) {
    socket.send(JSON.stringify(payload));
  }
}

function connectWS() {
  const protocol = location.protocol === "https:" ? "wss:" : "ws:";
  socket = new WebSocket(`${protocol}//${location.host}/ws`);

  socket.onopen = () => {
    wsStatus.classList.add("connected");
    wsLabel.textContent = "Conectado";
  };

  socket.onmessage = (event) => {
    const data = JSON.parse(event.data);

    cpuVal.textContent = `${data.cpu_percent.toFixed(1)}%`;
    ramVal.textContent = `${data.ram_percent.toFixed(1)}%`;
    ramSub.textContent = `${data.ram_used_gb.toFixed(1)} / ${data.ram_total_gb.toFixed(1)} GB`;

    updateGauge(cpuRing, cpuBar, data.cpu_percent);
    updateGauge(ramRing, ramBar, data.ram_percent);

    tempCpuVal.textContent = data.cpu_temp_c > 0 ? `${Math.round(data.cpu_temp_c)} °C` : "N/A";
    tempGpuVal.textContent = data.gpu_temp_c > 0 ? `${Math.round(data.gpu_temp_c)} °C` : "N/A";
    netVal.textContent = `${formatSpeed(data.net_down_kbs)} / ${formatSpeed(data.net_up_kbs)}`;
    diskVal.textContent = `${data.disk_percent.toFixed(1)}%`;

    // Actualizar pantalla MEDIA
    if (data.media_title) {
      trackTitle.textContent = data.media_title;
      trackArtist.textContent = data.media_artist || "";
    }
    updatePlayPauseIcon(String(data.media_status || "").toLowerCase() === "playing");
    updateAlbumArt(data.media_art);
    if (!isDraggingVolume && typeof data.volume === "number") {
      volSlider.value = data.volume;
      volVal.textContent = `${data.volume}%`;
    }
    // Actualizar estado de botones MACROS
    updateLockButton(Boolean(data.pc_locked));
    updateMicButton(Boolean(data.mic_muted));
  };

  socket.onclose = () => {
    wsStatus.classList.remove("connected");
    wsLabel.textContent = "Desconectado";
    setTimeout(connectWS, 2000);
  };
}

connectWS();

// Botones de control multimedia (Anterior, Play/Pausa, Siguiente)
document.querySelectorAll("[data-media]").forEach((btn) => {
  btn.addEventListener("click", () => {
    sendCommand({ action: "media", cmd: btn.dataset.media });
  });
});

// Botones de la pantalla MACROS
document.querySelectorAll("[data-macro]").forEach((btn) => {
  btn.addEventListener("click", () => {
    sendCommand({ action: "macro", cmd: btn.dataset.macro });
  });
});

// Slider de volumen con protección para no "saltar" mientras arrastrás el dedo
volSlider.addEventListener("pointerdown", () => { isDraggingVolume = true; });
volSlider.addEventListener("pointerup", () => { isDraggingVolume = false; });
volSlider.addEventListener("pointercancel", () => { isDraggingVolume = false; });
volSlider.addEventListener("input", () => {
  const val = Number(volSlider.value);
  volVal.textContent = `${val}%`;
  sendCommand({ action: "volume", value: val });
});

// Navegación del carrusel + clic en los puntitos
const carousel = document.getElementById("carousel");
const dots = document.querySelectorAll(".dot");

carousel.addEventListener("scroll", () => {
  const index = Math.round(carousel.scrollLeft / window.innerWidth);
  dots.forEach((dot, i) => dot.classList.toggle("active", i === index));
});

dots.forEach((dot) => {
  dot.addEventListener("click", () => {
    const index = Number(dot.dataset.index);
    carousel.scrollTo({ left: index * window.innerWidth, behavior: "smooth" });
  });
});
