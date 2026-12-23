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

const wsStatus = document.getElementById("ws-status");
const wsLabel = document.getElementById("ws-label");

function formatSpeed(kbs) {
  if (kbs >= 1024) return `${(kbs / 1024).toFixed(1)}M`;
  return `${Math.round(kbs)}K`;
}

const CIRCUMFERENCE = 2 * Math.PI * 52; // ~326.72

function getColor(percent) {
  if (percent >= 85) return "#f85149"; // Rojo
  if (percent >= 65) return "#d29922"; // Amarillo
  return "#58a6ff";                    // Azul
}

function updateGauge(ringEl, barEl, percent) {
  const offset = CIRCUMFERENCE - (percent / 100) * CIRCUMFERENCE;
  const color = getColor(percent);

  ringEl.style.strokeDashoffset = offset;
  ringEl.style.stroke = color;
  barEl.style.width = `${percent}%`;
  barEl.style.background = color;
}

function connectWS() {
  const protocol = location.protocol === "https:" ? "wss:" : "ws:";
  const ws = new WebSocket(`${protocol}//${location.host}/ws`);

  ws.onopen = () => {
    wsStatus.classList.add("connected");
    wsLabel.textContent = "Conectado";
  };

  ws.onmessage = (event) => {
    const data = JSON.parse(event.data);
    const cpu = data.cpu_percent;
    const ram = data.ram_percent;

    cpuVal.textContent = `${cpu.toFixed(1)}%`;
    ramVal.textContent = `${ram.toFixed(1)}%`;
    ramSub.textContent = `${data.ram_used_gb.toFixed(1)} / ${data.ram_total_gb.toFixed(1)} GB`;

    updateGauge(cpuRing, cpuBar, cpu);
    updateGauge(ramRing, ramBar, ram);

    tempCpuVal.textContent = data.cpu_temp_c > 0 ? `${Math.round(data.cpu_temp_c)} °C` : "N/A";
    tempGpuVal.textContent = data.gpu_temp_c > 0 ? `${Math.round(data.gpu_temp_c)} °C` : "N/A";
    netVal.textContent = `${formatSpeed(data.net_down_kbs)} / ${formatSpeed(data.net_up_kbs)}`;
    diskVal.textContent = `${data.disk_percent.toFixed(1)}%`;
  };

  ws.onclose = () => {
    wsStatus.classList.remove("connected");
    wsLabel.textContent = "Desconectado";
    setTimeout(connectWS, 2000);
  };
}

connectWS();

// Slider de volumen (solo visual por ahora)
const volSlider = document.getElementById("vol-slider");
const volVal = document.getElementById("vol-val");
volSlider.addEventListener("input", () => {
  volVal.textContent = `${volSlider.value}%`;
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
