(() => {
  // 0. Subtle Golden Epic Beam Embers
  const canvas = document.getElementById("emberCanvas");
  const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  if (canvas && !reducedMotion) {
    const ctx = canvas.getContext("2d");
    if (ctx) {
      let width = 0;
      let height = 0;
      const motes = [];
      const count = 42;

      const resize = () => {
        const rect = canvas.getBoundingClientRect();
        width = canvas.width = Math.max(1, Math.floor(rect.width));
        height = canvas.height = Math.max(1, Math.floor(rect.height));
      };

      const spawn = (randomY) => {
        const inBeam = Math.random() > 0.45;
        const spread = inBeam ? Math.min(260, width * 0.35) : width;
        const cx = inBeam ? width / 2 + (Math.random() - 0.5) * spread : Math.random() * width;
        return {
          x: cx,
          y: randomY ? Math.random() * height : height + Math.random() * 50,
          r: 1.0 + Math.random() * 2.1,
          vy: 0.35 + Math.random() * 0.75,
          vx: (Math.random() - 0.5) * 0.25,
          alpha: 0.25 + Math.random() * 0.65,
          hue: Math.random() > 0.25 ? "255, 198, 66" : "255, 148, 42",
          phase: Math.random() * Math.PI * 2,
        };
      };

      resize();
      for (let i = 0; i < count; i++) motes.push(spawn(true));
      window.addEventListener("resize", resize);

      const tick = () => {
        ctx.clearRect(0, 0, width, height);
        for (const p of motes) {
          p.y -= p.vy;
          p.phase += 0.024;
          p.x += p.vx + Math.sin(p.phase) * 0.2;
          const fade = Math.min(1, p.y / (height * 0.22)) * Math.min(1, (height - p.y) / 90);
          const a = Math.max(0, p.alpha * fade);
          ctx.beginPath();
          ctx.arc(p.x, p.y, p.r, 0, Math.PI * 2);
          ctx.fillStyle = `rgba(${p.hue}, ${a.toFixed(3)})`;
          ctx.fill();
          if (p.y < -12 || p.x < -20 || p.x > width + 20) {
            Object.assign(p, spawn(false));
          }
        }
        requestAnimationFrame(tick);
      };
      requestAnimationFrame(tick);
    }
  }

  // 1. Mobile Navigation Drawer
  const navToggle = document.getElementById("navToggle");
  const mobileMenu = document.getElementById("mobileMenu");
  if (navToggle && mobileMenu) {
    navToggle.addEventListener("click", () => {
      const open = !mobileMenu.hidden;
      mobileMenu.hidden = open;
      navToggle.setAttribute("aria-expanded", String(!open));
    });
    mobileMenu.querySelectorAll("a").forEach((a) => {
      a.addEventListener("click", () => {
        mobileMenu.hidden = true;
        navToggle.setAttribute("aria-expanded", "false");
      });
    });
  }

  // 2. Hero Product Window Switcher
  const heroBtns = document.querySelectorAll("[data-hero-view]");
  const heroPanels = document.querySelectorAll("[data-hero-panel]");
  const heroBarTitle = document.getElementById("heroBarTitle");
  const heroBarBadge = document.getElementById("heroBarBadge");

  heroBtns.forEach((btn) => {
    btn.addEventListener("click", () => {
      const view = btn.dataset.heroView;
      heroBtns.forEach((b) => {
        const active = b === btn;
        b.classList.toggle("is-active", active);
        b.setAttribute("aria-selected", String(active));
      });
      heroPanels.forEach((p) => {
        p.classList.toggle("is-active", p.dataset.heroPanel === view);
      });
      if (heroBarTitle) {
        heroBarTitle.textContent =
          view === "aradgate" ? "赛丽亚运维台 · AradGate" : "装备词典 · PvfForge 桌面端";
      }
      if (heroBarBadge) {
        heroBarBadge.textContent =
          view === "aradgate" ? "DOCKER + WEB CONSOLE" : "MYGO NATIVE UI";
      }
    });
  });

  // 3. PvfForge Gallery + Lightbox
  const screenshots = [
    {
      src: "./assets/pvfforge/02-directory-code.png",
      alt: "PvfForge 汉化原始目录树与代码视图双向同步",
      title: "PvfForge — 汉化目录树与代码视图双向同步",
    },
    {
      src: "./assets/pvfforge/03-media-npk.png",
      alt: "PvfForge 客户端 NPK IMG 贴图与 ANI 动画浏览器",
      title: "PvfForge — NPK / IMG 贴图与 ANI 动画浏览器",
    },
    {
      src: "./assets/pvfforge/04-kb-search.png",
      alt: "PvfForge 内置技术知识库与 Nut API 全文检索",
      title: "PvfForge — 内置 3,979 篇技术知识库与 Nut API",
    },
    {
      src: "./assets/pvfforge/05-settings-mcp.png",
      alt: "PvfForge 统一设置中心与内置实时 HTTP MCP 服务",
      title: "PvfForge — 桌面内置实时 Streamable HTTP MCP",
    },
    {
      src: "./assets/pvfforge/01-equipment-preview.png",
      alt: "PvfForge 仿游戏装备预览与直改界面",
      title: "PvfForge — 仿游戏装备预览与所见即所得直改",
    },
  ];

  const gallerySlots = document.querySelectorAll(".gallery-slot");
  const shotImage = document.getElementById("shotImage");
  const shotTitle = document.getElementById("shotTitle");
  const shotZoomBtn = document.getElementById("shotZoomBtn");
  const lightbox = document.getElementById("lightbox");
  const lightboxImg = document.getElementById("lightboxImg");
  const lightboxTitle = document.getElementById("lightboxTitle");

  let activeShot = 0;

  function showShot(idx) {
    const item = screenshots[idx];
    if (!item) return;
    activeShot = idx;
    if (shotImage) {
      shotImage.src = item.src;
      shotImage.alt = item.alt;
    }
    if (shotTitle) shotTitle.textContent = item.title;
    gallerySlots.forEach((el) => {
      const on = Number(el.dataset.shot) === idx;
      el.classList.toggle("is-active", on);
      el.setAttribute("aria-selected", String(on));
    });
  }

  gallerySlots.forEach((el) => {
    el.addEventListener("click", () => showShot(Number(el.dataset.shot || 0)));
  });

  function openLightbox(src, title) {
    if (!lightbox || !lightboxImg) return;
    lightboxImg.src = src;
    lightboxImg.alt = title;
    if (lightboxTitle) lightboxTitle.textContent = title;
    lightbox.hidden = false;
    document.body.style.overflow = "hidden";
  }

  function closeLightbox() {
    if (!lightbox) return;
    lightbox.hidden = true;
    document.body.style.overflow = "";
  }

  if (shotZoomBtn) {
    shotZoomBtn.addEventListener("click", () => {
      const item = screenshots[activeShot];
      if (item) openLightbox(item.src, item.title);
    });
  }
  if (shotImage) {
    shotImage.addEventListener("click", () => {
      const item = screenshots[activeShot];
      if (item) openLightbox(item.src, item.title);
    });
  }
  document.querySelectorAll("[data-zoom-src]").forEach((el) => {
    el.addEventListener("click", () => {
      openLightbox(el.dataset.zoomSrc || "", el.dataset.zoomTitle || "预览");
    });
  });
  document.querySelectorAll("[data-close-lightbox]").forEach((el) => {
    el.addEventListener("click", closeLightbox);
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && lightbox && !lightbox.hidden) closeLightbox();
  });

  // 4. AradGate Workbench Tabs
  const wbTabs = document.querySelectorAll(".wb-tab");
  const wbPanels = document.querySelectorAll("[data-console-panel]");

  wbTabs.forEach((tab) => {
    tab.addEventListener("click", () => {
      const target = tab.dataset.console;
      wbTabs.forEach((t) => {
        const active = t === tab;
        t.classList.toggle("is-active", active);
        t.setAttribute("aria-selected", String(active));
      });
      wbPanels.forEach((p) => {
        p.classList.toggle("is-active", p.dataset.consolePanel === target);
      });
    });
  });

  // 5. AradGate 3-Tier PVF Protection Switcher
  const protectCopy = {
    none:
      "<strong>none（默认明文）</strong>：不对客户端 Script.pvf 加密，适合本地调试与快速迭代，服务端与客户端保持完全一致。",
    verify:
      "<strong>verify（完整性校验）</strong>：登录时核验客户端 Script.pvf 哈希与服务端版本一致，拦截旧包或篡改包，零解密开销。",
    encrypt:
      "<strong>RFC 8439 ChaCha20 流式加密</strong>：服务端始终保留明文，登录时经内存下发密钥，开源 <code>ijl15.dll</code> 在 <code>DllMain</code> 读取并擦除环境变量，透明解密零落盘。",
  };

  const protectBtns = document.querySelectorAll(".protect-btn");
  const protectDesc = document.getElementById("protectDesc");

  protectBtns.forEach((btn) => {
    btn.addEventListener("click", () => {
      const mode = btn.dataset.protect;
      protectBtns.forEach((b) => b.classList.toggle("is-selected", b === btn));
      if (protectDesc && mode && protectCopy[mode]) {
        protectDesc.innerHTML = protectCopy[mode];
      }
    });
  });

  // 6. Quick Start Switcher
  const segBtns = document.querySelectorAll(".seg-btn");
  const qsPanels = document.querySelectorAll("[data-qs-panel]");

  segBtns.forEach((btn) => {
    btn.addEventListener("click", () => {
      const target = btn.dataset.qs;
      segBtns.forEach((b) => {
        const active = b === btn;
        b.classList.toggle("is-active", active);
        b.setAttribute("aria-selected", String(active));
      });
      qsPanels.forEach((p) => {
        p.classList.toggle("is-active", p.dataset.qsPanel === target);
      });
    });
  });

  // 7. Copy Buttons
  document.querySelectorAll("[data-copy-target]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const id = btn.dataset.copyTarget;
      const el = id ? document.getElementById(id) : null;
      if (!el) return;
      const original = btn.textContent;
      try {
        await navigator.clipboard.writeText((el.textContent || "").trim());
        btn.textContent = "已复制";
        btn.classList.add("is-copied");
      } catch {
        const range = document.createRange();
        range.selectNodeContents(el);
        const sel = window.getSelection();
        if (sel) {
          sel.removeAllRanges();
          sel.addRange(range);
        }
        btn.textContent = "已选中";
      }
      setTimeout(() => {
        btn.textContent = original;
        btn.classList.remove("is-copied");
      }, 1600);
    });
  });
})();
