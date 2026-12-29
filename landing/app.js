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

  // 6. Real-World Showcase 5-Scene Switcher
  const showcaseScenes = [
    {
      src: "./assets/showcase/03-dictionary-lv75-epic.jpg",
      alt: "实机验收：装备辞典 Lv75 史诗收录与霸王契约等级减 5 生效",
      title: "实机验收 · 装备辞典 Lv75 史诗与霸王契约生效",
      prompt:
        "「把 75 级以上的装备等级全部调整到 75 级，掉落等级对齐到 70 级，并把这批 70 以上的收录进装备词典。」",
      result:
        "执行 <code>op-000010</code> / <code>op-000014~18</code>：批量将 478 件 80 级装备调整为 Lv.75，自动剔除 23 件官方未完工占位装，将 365 件正式装备（186 粉 + 179 史诗）精确补录进辞典；实机开启霸王契约直接显示 <strong>等級 70 以上可以使用 (75-5)</strong>。",
    },
    {
      src: "./assets/showcase/04-dungeon-clearreward-rare.jpg",
      alt: "实机验收：幽暗密林通关翻牌双真紫，零白蓝假紫",
      title: "实机验收 · 幽暗密林通关翻牌双真紫",
      prompt:
        "「1–70 级掉落不掉假紫，仅掉真紫、粉装与对应等级史诗；清退全服假紫，并评估 790 件假紫贴图能否删除。」",
      result:
        "执行 <code>op-000001~09</code> / <code>op-000011~13</code>：全服 790 件假紫掉落归零并隐身辞典、移除赛丽亚/德利拉菜单；启用 144 件 1–44 级经典旧史诗并对齐 <code>grade 75</code>；反查引用证实 98 个图标与 <code>.lay</code> 被真装共用，<strong>成功拦截误删贴图风险</strong>。",
    },
    {
      src: "./assets/showcase/01-cashshop-packages.jpg",
      alt: "实机验收：商城礼包页仅保留 189 个稀有装扮礼盒与 2 个功能盒",
      title: "实机验收 · 商城礼包页 1/16（仅留天空套与 2 个功能盒）",
      prompt:
        "「把商城里没用的普通时装礼盒全部删除，仅保留每个职业的稀有装扮（天空套）。」",
      result:
        "执行 <code>op-000020</code>：逐类抽检 2,057 个礼包内部品级，精准删除 <strong>1,866 个</strong>普通/节日/搞怪礼盒，保留全部 <strong>189 个</strong>各职业天空套 + 2 个功能盒（武器装扮、高级克隆装扮），零悬空引用且不触碰 13.6 万 token 散装区。",
    },
    {
      src: "./assets/showcase/02-cashshop-contracts.jpg",
      alt: "实机验收：商城时效道具页上架 7/15/30 天达人与霸王契约并标 HOT",
      title: "实机验收 · 商城时效道具页（30 天达人契约 300 D币 + HOT）",
      prompt:
        "「把达人契约和霸王契约加入商城，配齐 7 / 15 / 30 天档位。」",
      result:
        "执行 <code>op-000019</code>：使用 <code>pvf_stage_patch_fields</code> 局部修补 <code>[premium]</code>，上架 7 / 15 / 30 天达人与霸王契约，定价 <strong>100 / 200 / 300 点券</strong> 并全部标记 <strong>HOT（人氣）</strong>，自动保留防大退消失的底层锚点条目。",
    },
    {
      src: "./assets/showcase/05-dungeon-boss-white-clue.jpg",
      alt: "实机排错彩蛋：幽暗密林 Lv.4 Boss 掉落白装釘頭長棍线索",
      title: "实机排错彩蛋 · 反汇编锁定 df_game_r Lv≤9 引擎硬编码",
      prompt:
        "「3 级小号实测幽暗密林：翻牌双真紫，但击杀 Lv.4 牛头巨兽怎么掉了一件白装釘頭長棍？」",
      result:
        "排查 PVF 掉落与怪物表无误后，直接反汇编服务端 <code>df_game_r</code>（<code>0x085f15be</code>），锁定 Neople 引擎硬编码：<strong>if (level &lt;= 9 &amp;&amp; rarity == 2) rarity = 0</strong>（1–9 级怪物紫装强降白装），精准区分引擎逻辑与 PVF 配置。",
    },
  ];

  const scBtns = document.querySelectorAll(".showcase-scene");
  const scImage = document.getElementById("scImage");
  const scBarTitle = document.getElementById("scBarTitle");
  const scPrompt = document.getElementById("scPrompt");
  const scResult = document.getElementById("scResult");
  const scZoomBtn = document.getElementById("scZoomBtn");

  let activeSc = 0;

  function showScene(idx) {
    const item = showcaseScenes[idx];
    if (!item) return;
    activeSc = idx;
    if (scImage) {
      scImage.src = item.src;
      scImage.alt = item.alt;
    }
    if (scBarTitle) scBarTitle.textContent = item.title;
    if (scPrompt) scPrompt.textContent = item.prompt;
    if (scResult) scResult.innerHTML = item.result;
    scBtns.forEach((btn) => {
      const on = Number(btn.dataset.sc) === idx;
      btn.classList.toggle("is-active", on);
      btn.setAttribute("aria-selected", String(on));
    });
  }

  scBtns.forEach((btn) => {
    btn.addEventListener("click", () => showScene(Number(btn.dataset.sc || 0)));
  });
  if (scZoomBtn) {
    scZoomBtn.addEventListener("click", () => {
      const item = showcaseScenes[activeSc];
      if (item) openLightbox(item.src, item.title);
    });
  }
  if (scImage) {
    scImage.addEventListener("click", () => {
      const item = showcaseScenes[activeSc];
      if (item) openLightbox(item.src, item.title);
    });
  }

  // 6.5 Full 14-Round Sanitized Transcript (Left-Right Chat Bubbles)
  const transcriptMessages = [
    {
      round: "ROUND 01",
      phase: "drop",
      role: "user",
      body: "<p>pvfforge 这个 mcp 有了嘛？看看有哪些工具</p>",
    },
    {
      round: "ROUND 01",
      phase: "drop",
      role: "agent",
      tags: [{ text: "MCP · 33 工具就绪", cls: "chat-tag-ok" }],
      body: `<p>已经接入 <strong>pvfforge</strong> MCP，共有 <strong>33 个工具</strong>（支持在隔离 staging 会话中安全读写/修改 <code>Script.pvf</code>）：</p>
        <ul>
          <li><strong>会话与查询分析（12）</strong>：<code>pvf_info</code>、<code>pvf_search</code>、<code>pvf_read_file</code>、<code>pvf_item_detail</code>、<code>pvf_trace</code>、<code>pvf_find_references</code>、<code>pvf_read_icon</code> 等</li>
          <li><strong>暂存编辑与批量操作（8）</strong>：<code>pvf_stage_patch_fields</code>、<code>pvf_stage_patch_lst</code>、<code>pvf_batch_edit</code>、<code>pvf_fork_asset</code>、<code>pvf_clone_item</code> 等</li>
          <li><strong>校验、回滚与移植（6）</strong>：<code>pvf_status</code>、<code>pvf_diff</code>、<code>pvf_validate</code>、<code>pvf_rollback</code>、<code>pvf_ref_diff</code>、<code>pvf_ref_port</code></li>
          <li><strong>资源包与知识库（7）</strong>：<code>pvf_pkg_*</code>（导出/导入/野包识别）+ <code>kb_search</code>、<code>kb_show</code>、<code>kb_nut_api</code></li>
        </ul>
        <p>需要我现在调一下 <code>pvf_info</code> 看看当前是否已加载好 PVF 吗？</p>`,
    },
    {
      round: "ROUND 02",
      phase: "drop",
      role: "user",
      body: "<p>看下，然后有个事儿要你去做 /</p>",
    },
    {
      round: "ROUND 02",
      phase: "drop",
      role: "agent",
      tags: [{ text: "pvf_info" }, { text: "staging_clean: true", cls: "chat-tag-ok" }],
      body: `<p>已检查，当前环境全部加载就绪：</p>
        <ul>
          <li><strong>主 PVF</strong>：<code>Script.pvf</code>（<code>tw</code> 编码，<strong>422,010</strong> 文件 / 709,008 字符串 / 34 个注册表）</li>
          <li><strong>客户端贴图</strong>：<code>ImagePacks2</code>（2,730 个 NPK / <strong>147,703</strong> 张 IMG）</li>
          <li><strong>知识库 &amp; 暂存区</strong>：内置知识库已加载，暂存区干净（<code>&lt;session-id&gt;</code>），装备 78,322、怪物 1,991、副本 336</li>
        </ul>
        <p>说吧，要做什么事？</p>`,
    },
    {
      round: "ROUND 03",
      phase: "drop",
      role: "user",
      body: "<p>帮我把 1-70 的掉落修改一下，不掉假紫，仅掉落真紫和粉装备以及对应等级史诗装备</p>",
    },
    {
      round: "ROUND 03",
      phase: "drop",
      role: "agent",
      tags: [{ text: "pvf_search" }, { text: "先查档再确认" }],
      body: `<p>我先摸清了当前 PVF 的装备池与掉落配置，有几个关键实测情况先和你确认：</p>
        <ul>
          <li><strong>假紫池</strong>：1–70 级假紫共 <strong>732 件</strong>；同级真紫已有 <strong>2,390 件</strong>、粉装 <strong>1,363 件</strong>。将假紫 <code>[creation rate]</code> 归零（不删本体）即可只出真紫。</li>
          <li><strong>史诗池关键发现</strong>：1–44 级原档可掉落史诗为 <strong>0 件</strong>（150 件旧史诗均无 <code>[creation rate]</code>）；且 70 级史诗 <code>[grade]=75</code>，原偏移表最高只掉到 71–73，需微调上限。</li>
        </ul>
        <p>请确认：① 掉落来源是否全部统一改（白图 + 深渊 + 翻牌 + 物件）？② 紫/粉/史诗目标占比？③ 是否启用 1–44 级旧史诗并放宽 <code>grade 75</code> 偏移？</p>`,
    },
    {
      round: "ROUND 04",
      phase: "drop",
      role: "user",
      body: `<p>全部采用推荐方案：</p>
        <ul>
          <li>白图怪物 + 深渊 + 通关翻牌 + 地图物件全部白蓝归零</li>
          <li>平衡怀旧型：白图 紫85% / 粉12% / 史诗3%；深渊 紫60% / 粉25% / 史诗15%；翻牌 紫80% / 粉15% / 史诗5%</li>
          <li>启用 1-44 级旧史诗权重，并微调偏移表让 70 级怪掉 70 级史诗（<code>grade 75</code>）</li>
        </ul>`,
    },
    {
      round: "ROUND 04",
      phase: "drop",
      role: "agent",
      tags: [
        { text: "op-000001 ~ op-000008", cls: "chat-tag-op" },
        { text: "871 files · 0 errors", cls: "chat-tag-ok" },
      ],
      body: `<p>已全部修改并校验通过，共暂存 <strong>871 个文件</strong>，<code>pvf_validate</code>：<strong>871 checked / 0 errors</strong>：</p>
        <ul>
          <li><strong>关闭假紫掉落（<code>op-000001</code>）</strong>：722 件 1–70 级假紫 <code>[creation rate]</code> 归零（其余 10 件本为 0），核查世界/独立掉落无残留。</li>
          <li><strong>启用低级旧史诗（<code>op-000002</code>）</strong>：自动排除 6 件史诗称号，对其余 <strong>144 件</strong> 1–44 级经典旧史诗写入 <code>[creation rate] 500</code>，全阶段可掉落史诗达 756 件。</li>
          <li><strong>五份掉落表（<code>op-000003~08</code>）</strong>：白蓝清零写入目标比例，1–70 级偏移 <code>+5</code>、71–73 级精准收口至 <code>grade 75</code>（同步修正 <code>itemdropinfo_object.etc</code> 第 142 级一处笔误）。</li>
        </ul>`,
    },
    {
      round: "ROUND 05",
      phase: "drop",
      role: "user",
      body: "<p>这样调整后假紫是不是就没用了？这批假紫是不是就可以清理掉了？你帮我看看具体要怎么做呢？</p>",
    },
    {
      round: "ROUND 05",
      phase: "drop",
      role: "agent",
      tags: [{ text: "pvf_find_references" }, { text: "安全护栏评估" }],
      body: `<p><strong>结论：刷图确实没用了，但不建议物理删文件/注销代码</strong>——老存档背包、邮件若留有假紫会导致读档问号甚至闪退，且关联 467 张魔法封印设计图、赛丽亚菜单与 <code>etc/randomoption/</code> 系统目录。</p>
        <ul>
          <li><strong>方案 A（推荐·零风险隐身）</strong>：全服 790 件假紫归零 + 核查 458 张设计图 + 追加进 <code>(r)unvisibleitem.etc</code> 辞典隐身 + 移除 NPC 魔法封印菜单。</li>
          <li><strong>方案 B（仅限全新清档）</strong>：先清全部入站引用，再成对注销 <code>.lst</code>、辞典与 467 张设计图，同时保留 <code>etc/randomoption/</code>。</li>
        </ul>
        <p>你想走方案 A 还是方案 B？</p>`,
    },
    {
      round: "ROUND 06",
      phase: "drop",
      role: "user",
      body: "<p>方案 A。还有一个事儿，需要把 75 级以上的装备等级全部调整到 75 级，不然爆出来也没有办法使用对吧</p>",
    },
    {
      round: "ROUND 06",
      phase: "drop",
      role: "agent",
      tags: [
        { text: "op-000009 ~ op-000013", cls: "chat-tag-op" },
        { text: "1,353 files · 0 errors", cls: "chat-tag-ok" },
      ],
      body: `<p>已按<strong>方案 A + 80 级装备降 75 级</strong>全部完成（累计暂存 <strong>1,353 个文件</strong>，<code>pvf_validate</code> 0 errors）：</p>
        <ul>
          <li><strong>全服假紫清退（<code>op-000009 / 11~13</code>）</strong>：剩余 58 件高阶假紫归零（全服 <strong>790 件</strong>清零）、458 张设计图核查均为 0；790 个代码写入 <code>(r)unvisibleitem.etc</code>；移除赛丽亚与德利拉的魔法封印菜单。</li>
          <li><strong>佩戴等级调整（<code>op-000010</code>）</strong>：全部 <strong>478 件</strong> 80 级装备 <code>[minimum level]</code> 统一改为 <code>75</code>（复查 76–200 级现为 0 件）。</li>
        </ul>`,
    },
    {
      round: "ROUND 07",
      phase: "dict",
      role: "user",
      body: "<p>全服 790 件假紫他们的贴图是不是可以删除？你帮我看下整体这个数据是多大？然后装备词典里面要把这批 70 以上的也收录进去，满级是 70 但是有达人契约或者霸王契约，掉落等级也要调整到 70 级</p>",
    },
    {
      round: "ROUND 07",
      phase: "dict",
      role: "agent",
      tags: [
        { text: "op-000014 ~ op-000018", cls: "chat-tag-op" },
        { text: "1,436 files · 0 errors", cls: "chat-tag-ok" },
      ],
      body: `<p>已核查并全部执行完毕（累计暂存 <strong>1,436 个文件</strong>，0 errors）：</p>
        <ul>
          <li><strong>790 件假紫贴图不能删</strong>：扫描全部 98 个图标 <code>.img</code> 与穿戴外观 <code>.lay</code>（如 <code>gunner.lay</code> 被 8,439 件装备共享），全部与真紫/粉/史诗共用；790 个脚本仅约 <strong>0.4 MB</strong>，专属角标仅几 KB，无需冒险裁剪。</li>
          <li><strong>掉落等级对齐（<code>op-000014~15</code>）</strong>：208 件 75 级粉装 <code>[grade] → 74</code>、180 件 75 级史诗 <code>[grade] → 75</code>，70 满级开启霸王契约即可直接穿戴。</li>
          <li><strong>精准补录装备辞典（<code>op-000016~18</code>）</strong>：自动剔除 <strong>23 件官方未完工占位装</strong>，将剩余 <strong>365 件正式装备</strong>（186 粉 + 179 史诗）按职业部位补录进 <code>(r)itemdictionary.etc</code>（11,691 → 12,056 行）并补齐 42 条基础表索引。</li>
        </ul>`,
    },
    {
      round: "ROUND 08",
      phase: "dict",
      role: "user",
      body: "<p>然后商城里面的要把达人契约和霸王契约加进去，再把那些没啥卵用的时装礼盒全部删除，仅留每个职业的稀有装扮</p>",
    },
    {
      round: "ROUND 08",
      phase: "dict",
      role: "agent",
      tags: [{ text: "pvf_read_file" }, { text: "etc/newcashshop.etc" }],
      body: `<p>已查完 <code>etc/newcashshop.etc</code> 与 <code>etc/premiumlist_new.etc</code>：</p>
        <ul>
          <li><strong>契约现状</strong>：<code>[premium]</code> 已有 3/7/15 天但缺少 <strong>30 天档</strong>且无 <code>HOT</code> 推荐标，后台 +5 穿戴/技能逻辑已完整。</li>
          <li><strong>礼包区 <code>[package]</code>（共 2,057 个）</strong>：精准识别出 <strong>189 个</strong>全 9 职业稀有装扮（天空套）礼包与 <strong>1,868 个</strong>普通/节日/恶搞礼盒。</li>
        </ul>
        <p>请确认契约定价档位，以及礼包区是否保留「武器装扮 / 高级克隆装扮」这 2 个功能盒？</p>`,
    },
    {
      round: "ROUND 09",
      phase: "dict",
      role: "user",
      body: "<p>契约仅保留 7天 / 15天 / 30天 并降价到 100 / 200 / 300 点券标 HOT 推荐；礼包区留 189 个稀有装扮 + 2 个功能盒，删掉其余 1,866 个</p>",
    },
    {
      round: "ROUND 09",
      phase: "dict",
      role: "agent",
      tags: [
        { text: "op-000019 ~ op-000020", cls: "chat-tag-op" },
        { text: "1,437 files · 0 errors", cls: "chat-tag-ok" },
      ],
      body: `<p>已使用 <code>pvf_stage_patch_fields</code> 精准修补 <code>etc/newcashshop.etc</code>（完全不触碰 13.6 万 token 的 <code>[avatar]</code> 散装区）：</p>
        <ul>
          <li><strong>达人 &amp; 霸王契约（<code>op-000019</code>）</strong>：7 / 15 / 30 天定价 <strong>100 / 200 / 300 点券</strong> + <strong>HOT</strong> 标，保留防大退锚点。</li>
          <li><strong>礼包清理（<code>op-000020</code>）</strong>：删除 <strong>1,866 个</strong>非稀有礼盒，保留 <strong>189 个天空套 + 2 个功能盒</strong>（武器装扮、高级克隆装扮），逐 token 核对 100% 匹配。</li>
          <li><strong>最终门禁</strong>：<code>pvf_validate</code> 全量检查 <strong>1,437 个文件 · 0 errors</strong>，可在 PvfForge 桌面端一键重打包推送 AradGate。</li>
        </ul>`,
    },
    {
      round: "ROUND 10–12",
      phase: "deploy",
      role: "user",
      body: "<p>我好像触发重建了，然后我要咋启动游戏呢？最新 pvf 从哪儿去搞呢？看看服务起来了没有</p>",
    },
    {
      round: "ROUND 10–12",
      phase: "deploy",
      role: "agent",
      tags: [
        { text: "AradGate 部署就绪", cls: "chat-tag-ok" },
        { text: "GM FTS5 重建完成" },
      ],
      body: `<p><strong>全起来了，一切正常！</strong>「已触发重建」表示 PvfForge 已把新 PVF 推送到 AradGate 并触发了服务端 GM 物品代码索引重建：</p>
        <ul>
          <li><strong>AradGate 网关/运维台</strong>：<code>http://&lt;server-ip&gt;:8080</code> 健康运行</li>
          <li><strong>游戏频道</strong>：<code>df_channel_r (7001)</code>、PVE 主频道 <code>siroco12 (30012)</code>、PK 频道 <code>siroco56 (30056)</code> 已加载新版 235 MB <code>Script.pvf</code> 就绪</li>
          <li><strong>客户端同步</strong>：在 AradGate 开启热更新（或直接从 PVF 版本管理下载覆盖客户端 <code>Script.pvf</code>），双击纯净登录器即可进游戏。</li>
        </ul>`,
    },
    {
      round: "ROUND 13",
      phase: "deploy",
      role: "user",
      body: "<p>卧槽，这个修改非常的顺滑。已经成功了。我想要把你这个 thread 导出来作为 github 的一个示例，你觉得如何？还有哪些修改我是可以去截图的啊？要不打个副本看看 /</p>",
      images: [
        {
          src: "./assets/showcase/01-cashshop-packages.jpg",
          title: "商城礼包页 1/16（仅留天空套与 2 个功能盒）",
        },
        {
          src: "./assets/showcase/03-dictionary-lv75-epic.jpg",
          title: "装备词典 Lv75 史诗 + 霸王契约 (75-5)",
        },
        {
          src: "./assets/showcase/02-cashshop-contracts.jpg",
          title: "30 天达人契约 300 D币 + HOT 人气标",
        },
      ],
    },
    {
      round: "ROUND 13",
      phase: "deploy",
      role: "agent",
      tags: [{ text: "实机验证通过", cls: "chat-tag-ok" }],
      body: `<p>这三张实拍太顶了！原 80 级史诗<strong>「幽魂魅影腰帶」</strong>直接出现在 Lv75 装备词典并触发霸王契约显示 <code>等級70以上可以使用 (75-5)</code>，角色状态栏同步点亮双契约图标。</p>
        <p>非常适合整理成脱敏版 GitHub Showcase！强烈建议直接进副本打一把，顺便把翻牌真紫掉落也截上。</p>`,
    },
    {
      round: "ROUND 14",
      phase: "deploy",
      role: "user",
      body: "<p>不是怎么还出了个白的</p>",
      images: [
        {
          src: "./assets/showcase/05-dungeon-boss-white-clue.jpg",
          title: "幽暗密林 Lv.4 牛头巨兽掉落白装釘頭長棍",
        },
        {
          src: "./assets/showcase/04-dungeon-clearreward-rare.jpg",
          title: "幽暗密林通关翻牌双真紫（懲罰者 + 秋葉刀）",
        },
      ],
    },
    {
      round: "ROUND 14",
      phase: "deploy",
      role: "agent",
      tags: [
        { text: "df_game_r 反汇编", cls: "chat-tag-op" },
        { text: "0x085f15be 硬编码锁定", cls: "chat-tag-ok" },
      ],
      body: `<p>哈哈，这把副本没白打，<strong>直接抓出 Neople 引擎 <code>df_game_r</code> 里的硬编码暗坑！</strong></p>
        <p>反汇编 <code>CRandomOptionItemHandle::choose_item</code>（<code>0x085f15be</code>）确认：</p>
        <pre class="chat-code mono"><code>// df_game_r 0x085f15be（在读取 PVF 的 [random application] 之前执行）
if (level &lt;= 9 &amp;&amp; rarity == 2 /* 紫装 */) {
    rarity = 0;   // 强行把 1~9 级怪物掉出来的紫装降级成白装 (0)
    return -1;
}</code></pre>
        <ul>
          <li><strong>为什么翻牌是双真紫？</strong>翻牌流程跳过该分支，正常按新表出货（<code>懲罰者</code> + <code>秋葉刀</code>）。</li>
          <li><strong>Lv.10 ~ 70 副本不受影响</strong>：10 级以上 100% 只掉真紫 / 粉 / 史诗；若连 1–9 级新手图也要禁白装，在 Frida/DP2 脚本短路 <code>0x085f1560</code> 返回 <code>-1</code> 即可，无需改动 PVF。</li>
        </ul>`,
    },
  ];

  const chatStream = document.getElementById("chatStream");
  const chatFilterBtns = document.querySelectorAll("[data-chat-filter]");
  const chatExpandBtn = document.getElementById("chatExpandBtn");

  function renderChat(filter) {
    if (!chatStream) return;
    const list =
      filter === "all"
        ? transcriptMessages
        : transcriptMessages.filter((m) => m.phase === filter);

    let lastRound = "";
    const parts = [];
    for (const msg of list) {
      if (msg.round !== lastRound) {
        parts.push(`<div class="chat-round-divider mono">${msg.round}</div>`);
        lastRound = msg.round;
      }
      const isUser = msg.role === "user";
      const avatar = isUser ? "玩家" : "AI";
      const sender = isUser ? "用户 · 真实提问" : "PvfForge Agent · HTTP MCP";
      const tagsHtml = msg.tags
        ? `<div class="chat-tags">${msg.tags
            .map((t) => `<span class="chat-tag ${t.cls || ""}">${t.text}</span>`)
            .join("")}</div>`
        : "";
      const thumbsHtml = msg.images
        ? `<div class="chat-thumbs">${msg.images
            .map(
              (img) =>
                `<button type="button" class="chat-thumb" data-chat-zoom="${img.src}" data-chat-title="${img.title}"><img src="${img.src}" alt="${img.title}" loading="lazy" /><span>${img.title}</span></button>`
            )
            .join("")}</div>`
        : "";

      parts.push(`
        <div class="chat-row ${isUser ? "chat-row-user" : "chat-row-agent"}">
          <div class="chat-avatar" aria-hidden="true">${avatar}</div>
          <div class="chat-bubble-wrap">
            <div class="chat-sender mono"><strong>${sender}</strong></div>
            <div class="chat-bubble">${tagsHtml}${msg.body}${thumbsHtml}</div>
          </div>
        </div>
      `);
    }

    chatStream.innerHTML = parts.join("");
    chatStream.scrollTop = 0;

    chatStream.querySelectorAll("[data-chat-zoom]").forEach((btn) => {
      btn.addEventListener("click", () => {
        openLightbox(btn.dataset.chatZoom || "", btn.dataset.chatTitle || "实机截图");
      });
    });
  }

  renderChat("all");

  chatFilterBtns.forEach((btn) => {
    btn.addEventListener("click", () => {
      const f = btn.dataset.chatFilter || "all";
      chatFilterBtns.forEach((b) => {
        const on = b === btn;
        b.classList.toggle("is-active", on);
        b.setAttribute("aria-selected", String(on));
      });
      renderChat(f);
    });
  });

  if (chatExpandBtn && chatStream) {
    chatExpandBtn.addEventListener("click", () => {
      const expanded = chatStream.classList.toggle("is-expanded");
      chatExpandBtn.textContent = expanded ? "收起窗口 ↕" : "展开全部 ↕";
    });
  }

  // 7. Quick Start Switcher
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
