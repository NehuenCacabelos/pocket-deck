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
const volSlider = document.getElementById("vol-slider");
const volVal = document.getElementById("vol-val");

const wsStatus = document.getElementById("ws-status");
const wsLabel = document.getElementById("ws-label");

const CIRCUMFERENCE = 2 * Math.PI * 52;
let socket = null;
let isDraggingVolume = false;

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
    if (!isDraggingVolume && typeof data.volume === "number") {
      volSlider.value = data.volume;
      volVal.textContent = `${data.volume}%`;
    }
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

// Slider de volumen con protección para no "saltar" mientras arrastrás el dedo
volSlider.addEventListener("pointerdown", () => { isDraggingVolume = true; });
volSlider.addEventListener("pointerup", () => { isDraggingVolume = false; });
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
