let celebration = null;

function celebrationColors() {
  const styles = getComputedStyle(document.documentElement);
  const names = [
    "--confetti-1",
    "--confetti-2",
    "--confetti-3",
    "--confetti-4",
    "--confetti-5",
    "--confetti-6",
    "--confetti-7",
  ];
  const colors = names.map((name) => styles.getPropertyValue(name).trim()).filter(Boolean);
  if (!colors.length) colors.push("#0078D4", "#ffb900", "#c42b1c", "#107c10", "#ffffff");
  return colors;
}

export function stopCelebration() {
  if (!celebration) return;
  celebration.stop();
  celebration = null;
}

// 注: 复用 onboarding 有限庆祝动画；只在完成页运行，离开后立即释放 Canvas 与 rAF
export function startCelebration(root) {
  stopCelebration();
  const host = root || document.body;
  const canvas = document.createElement("canvas");
  canvas.className = "celebration-canvas";
  canvas.setAttribute("aria-hidden", "true");
  host.append(canvas);

  const ctx = canvas.getContext("2d");
  if (!ctx) {
    canvas.remove();
    return;
  }

  const width = host.clientWidth || window.innerWidth;
  const height = host.clientHeight || window.innerHeight;
  const dpr = Math.max(1, Math.min(2, window.devicePixelRatio || 1));
  canvas.width = Math.round(width * dpr);
  canvas.height = Math.round(height * dpr);
  canvas.style.width = `${width}px`;
  canvas.style.height = `${height}px`;
  ctx.scale(dpr, dpr);

  const colors = celebrationColors();
  const bursts = [
    { at: 0, x: 0.5, y: 0.26, count: 82, power: 1 },
    { at: 120, x: 0.39, y: 0.35, count: 48, power: 0.9 },
    { at: 180, x: 0.62, y: 0.36, count: 52, power: 0.95 },
    { at: 280, x: 0.48, y: 0.48, count: 44, power: 0.82 },
    { at: 360, x: 0.34, y: 0.25, count: 34, power: 0.78 },
    { at: 430, x: 0.68, y: 0.25, count: 36, power: 0.78 },
    { at: 560, x: 0.54, y: 0.18, count: 28, power: 0.7 },
    { at: 60, x: 0.5, y: 0.1, count: 72, power: 0.82, shower: true },
    { at: 260, x: 0.5, y: 0.12, count: 56, power: 0.72, shower: true },
  ];
  const particles = [];
  let raf = 0;
  let startedAt = 0;
  let stopped = false;

  function addBurst(item) {
    const cx = width * item.x;
    const cy = height * item.y;
    for (let index = 0; index < item.count; index += 1) {
      const angle = Math.random() * Math.PI * 2;
      const power = item.power || 1;
      const speed = (2.8 + Math.random() * 5.4) * power;
      const shower = item.shower === true;
      particles.push({
        x: shower ? width * (0.24 + Math.random() * 0.52) : cx,
        y: shower ? height * (0.06 + Math.random() * 0.16) : cy,
        vx: shower ? (Math.random() - 0.5) * 2.6 * power : Math.cos(angle) * speed,
        vy: shower ? (1.2 + Math.random() * 3.2) * power : Math.sin(angle) * speed - (1.5 + Math.random() * 1.8),
        size: 3 + Math.random() * 5.5,
        life: (shower ? 90 : 76) + Math.random() * 48,
        age: 0,
        spin: Math.random() * Math.PI,
        shape: Math.floor(Math.random() * 3),
        color: colors[Math.floor(Math.random() * colors.length)],
      });
    }
  }

  function frame(now) {
    if (stopped) return;
    if (!startedAt) startedAt = now;
    const elapsed = now - startedAt;
    bursts.forEach((item) => {
      if (!item.done && elapsed >= item.at) {
        item.done = true;
        addBurst(item);
      }
    });

    ctx.clearRect(0, 0, width, height);
    for (let index = particles.length - 1; index >= 0; index -= 1) {
      const particle = particles[index];
      particle.age += 1;
      particle.x += particle.vx;
      particle.y += particle.vy;
      particle.vx *= 0.985;
      particle.vy = particle.vy * 0.985 + 0.075;
      particle.spin += 0.16;
      const alpha = Math.max(0, 1 - particle.age / particle.life);
      ctx.save();
      ctx.globalAlpha = alpha;
      ctx.translate(particle.x, particle.y);
      ctx.rotate(particle.spin);
      ctx.fillStyle = particle.color;
      if (particle.shape === 1) {
        ctx.beginPath();
        ctx.ellipse(0, 0, particle.size * 0.45, particle.size * 0.75, 0, 0, Math.PI * 2);
        ctx.fill();
      } else if (particle.shape === 2) {
        ctx.fillRect(-particle.size * 0.18, -particle.size, particle.size * 0.36, particle.size * 1.85);
      } else {
        ctx.fillRect(-particle.size / 2, -particle.size / 2, particle.size, particle.size * 0.66);
      }
      ctx.restore();
      if (particle.age >= particle.life) particles.splice(index, 1);
    }

    if (elapsed < 2600 || particles.length) {
      raf = requestAnimationFrame(frame);
      return;
    }
    stopCelebration();
  }

  celebration = {
    stop() {
      stopped = true;
      if (raf) cancelAnimationFrame(raf);
      canvas.remove();
    },
  };
  raf = requestAnimationFrame(frame);
}
