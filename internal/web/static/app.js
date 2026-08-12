"use strict";

const $ = (id) => document.getElementById(id);

async function api(path, opts) {
  const res = await fetch(path, opts);
  let data = {};
  try { data = await res.json(); } catch (_) {}
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

// ---- status ----------------------------------------------------------------

let lastStatus = null;
let wasBusy = false;
let auToggling = false;

function renderStatus(s) {
  lastStatus = s;
  const pi = $("pill-install");
  pi.textContent = s.installed ? "설치됨" : "미설치";
  pi.className = "pill " + (s.installed ? "on" : "off");

  const pr = $("pill-run");
  pr.textContent = s.busy ? "작업 중…" : s.running ? `실행 중 (pid ${s.pid})` : "정지됨";
  pr.className = "pill " + (s.running ? "on" : "off");

  $("btn-install").disabled = s.busy;
  $("btn-start").disabled = s.busy || s.running || !s.installed;
  $("btn-stop").disabled = s.busy || !s.running;
  $("btn-world-import").disabled = s.busy || s.running;
  $("btn-hostfix").disabled = s.busy || s.running;
  $("btn-hostfix-steam").disabled = s.busy || s.running;
  $("btn-fixbuildings").disabled = s.busy || s.running;

  const isWorldJob = s.jobName === "world-import" || s.jobName === "host-fix" || s.jobName === "fix-buildings";
  $("install-spinner").hidden = !s.busy || isWorldJob;
  const st = $("install-state");
  const ws = $("world-state");
  if (s.busy) {
    if (isWorldJob) {
      ws.textContent = { "host-fix": "캐릭터 이어받는 중…", "fix-buildings": "건물 소유권 복구 중…" }[s.jobName] || "월드 가져오는 중…";
      ws.style.color = "";
      st.textContent = "";
    } else {
      st.textContent = "설치/업데이트 진행 중… (처음 설치는 수 분 걸립니다)";
      st.style.color = "";
    }
  } else if (s.jobError) {
    const el = isWorldJob ? ws : st;
    el.textContent = "오류: " + s.jobError;
    el.style.color = "var(--stop)";
    if (!isWorldJob) renderProgress(null);
  } else if (isWorldJob) {
    ws.textContent = "완료";
    ws.style.color = "var(--go)";
  } else if (s.jobName === "install" || s.jobName === "auto-update") {
    st.textContent = "완료";
    st.style.color = "var(--go)";
  } else {
    st.textContent = "";
  }
  // Refresh the world list when a world job just finished.
  if (wasBusy && !s.busy && isWorldJob) loadWorlds();
  wasBusy = s.busy;

  const asBox = $("as-enabled");
  if (document.activeElement !== asBox) asBox.checked = !!s.autoStart;

  const wd = s.autoRestart || {};
  const wdBox = $("wd-enabled");
  if (document.activeElement !== wdBox) wdBox.checked = !!wd.enabled;
  $("wd-state").textContent = wd.lastResult || "";

  const ab = s.autoBackup || {};
  const abBox = $("ab-enabled");
  if (document.activeElement !== abBox) abBox.checked = !!ab.enabled;
  $("ab-state").textContent = ab.lastResult || "";

  const au = s.autoUpdate || {};
  const auBox = $("au-enabled");
  if (!auToggling && document.activeElement !== auBox) auBox.checked = !!au.enabled;
  $("btn-au-check").disabled = !!au.checking;
  $("au-state").textContent = au.checking ? "버전 확인 중… (수십 초 걸림)" : (au.lastResult || "");

  $("world-active").textContent = s.activeWorld || "(기본)";
  $("conn-port").textContent = s.port || "8211";
  renderConnect(s);
}

function renderConnect(s) {
  const el = $("connect");
  if (!s.running) { el.innerHTML = ""; return; }
  const port = s.port || "8211";
  if (s.lanIP) {
    el.innerHTML = `로컬 접속 주소: <span class="addr">${s.lanIP}:${port}</span>`;
  } else {
    el.innerHTML = `접속 포트: <span class="addr">${port}</span>`;
  }
}

async function refreshStatus() {
  try { renderStatus(await api("/api/status")); }
  catch (e) { console.error(e); }
}

// ---- settings form ---------------------------------------------------------

function fieldEl(f) {
  const wrap = document.createElement("div");
  const bool = f.kind === "bool";
  wrap.className = "field" + (bool ? " bool" : "") +
    (["ServerName", "ServerDescription"].includes(f.key) ? " full" : "");

  const label = document.createElement("label");
  label.textContent = f.label;
  label.htmlFor = "f_" + f.key;

  let input;
  if (bool) {
    input = document.createElement("input");
    input.type = "checkbox";
    input.checked = /^true$/i.test(f.value);
  } else if (f.kind === "enum" && f.options && f.options.length) {
    input = document.createElement("select");
    for (const opt of f.options) {
      const o = document.createElement("option");
      o.value = o.textContent = opt;
      if (opt === f.value) o.selected = true;
      input.appendChild(o);
    }
  } else {
    input = document.createElement("input");
    input.type = (f.kind === "int" || f.kind === "float") ? "number" : "text";
    if (f.kind === "float") input.step = "0.1";
    input.value = f.value;
  }
  input.id = "f_" + f.key;
  input.dataset.key = f.key;
  input.dataset.kind = f.kind;

  const help = document.createElement("div");
  help.className = "help";
  help.textContent = f.help;

  wrap.append(label, input, help);
  return wrap;
}

async function loadSettings() {
  const { fields } = await api("/api/settings");
  const form = $("settings-form");
  form.innerHTML = "";
  for (const f of fields) form.appendChild(fieldEl(f));
}

function collectSettings() {
  const out = {};
  for (const el of document.querySelectorAll("#settings-form [data-key]")) {
    out[el.dataset.key] = el.dataset.kind === "bool"
      ? (el.checked ? "true" : "false")
      : el.value;
  }
  return out;
}

// ---- actions ---------------------------------------------------------------

function flash(id, msg, ok) {
  const el = $(id);
  el.textContent = msg;
  el.style.color = ok ? "var(--go)" : "var(--stop)";
}

$("btn-save").onclick = async () => {
  try {
    await api("/api/settings", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(collectSettings()),
    });
    flash("save-state", "저장됨. 실행 중이면 재시작 후 적용.", true);
  } catch (e) { flash("save-state", "오류: " + e.message, false); }
};

$("btn-install").onclick = async () => {
  try {
    await api("/api/install", { method: "POST" });
    $("install-log").hidden = false;
    refreshStatus();
    pollLogs();
  } catch (e) { flash("install-state", "오류: " + e.message, false); }
};

$("btn-start").onclick = async () => {
  try { await api("/api/server/start", { method: "POST" }); $("server-log").hidden = false; }
  catch (e) { alert("시작 실패: " + e.message); }
  refreshStatus();
};

$("btn-stop").onclick = async () => {
  try { await api("/api/server/stop", { method: "POST" }); }
  catch (e) { alert("정지 실패: " + e.message); }
  refreshStatus();
};

$("wd-enabled").onchange = async (e) => {
  try {
    await api("/api/autorestart", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled: e.target.checked }),
    });
  } catch (err) {
    e.target.checked = !e.target.checked;
    alert("자동 재시작 설정 실패: " + err.message);
  }
};

$("ab-enabled").onchange = async (e) => {
  try {
    await api("/api/autobackup", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled: e.target.checked }),
    });
  } catch (err) {
    e.target.checked = !e.target.checked;
    alert("자동 백업 설정 실패: " + err.message);
  }
};

$("btn-backup-now").onclick = async () => {
  try {
    await api("/api/autobackup/now", { method: "POST" });
    $("ab-state").textContent = "백업 중…";
  } catch (e) { $("ab-state").textContent = "오류: " + e.message; }
};

$("as-enabled").onchange = async (e) => {
  try {
    await api("/api/autostart", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled: e.target.checked }),
    });
  } catch (err) {
    e.target.checked = !e.target.checked;
    alert("자동 시작 설정 실패: " + err.message);
  }
};

$("au-enabled").onchange = async (e) => {
  auToggling = true;
  try {
    await api("/api/autoupdate", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ enabled: e.target.checked }),
    });
  } catch (err) {
    e.target.checked = !e.target.checked;
    $("au-state").textContent = "오류: " + err.message;
  }
  auToggling = false;
  refreshStatus();
};

$("btn-au-check").onclick = async () => {
  try {
    await api("/api/autoupdate/check", { method: "POST" });
    $("au-state").textContent = "버전 확인 중… (수십 초 걸림)";
  } catch (e) { $("au-state").textContent = "오류: " + e.message; }
};

// ---- worlds ----------------------------------------------------------------

async function loadWorlds() {
  let data;
  try { data = await api("/api/worlds"); }
  catch (e) { console.error(e); return; }
  $("world-active").textContent = data.active || "(기본)";
  renderHostFix(data.hostFix, data.hostFixSuggested);

  const stale = data.staleBuildings || 0;
  $("fixbuildings").hidden = stale === 0;
  $("fixbuildings-count").textContent = stale ? `옛 ID 소유 건물 ${stale}채` : "";
  if (stale) {
    const sel = $("fixbuildings-owner");
    const keep = sel.value;
    sel.innerHTML = "";
    for (const p of data.buildingOwners || []) {
      const o = document.createElement("option");
      o.value = p.uid;
      o.textContent = `${p.name || "(이름 없음)"} (Lv.${p.level})`;
      sel.appendChild(o);
    }
    if (keep) sel.value = keep;
  }
  const list = $("world-list");
  list.innerHTML = "";
  if (!data.worlds || !data.worlds.length) {
    const p = document.createElement("p");
    p.className = "muted";
    p.textContent = "발견된 월드가 없다. 아래에 월드 폴더 경로를 직접 입력할 수 있다.";
    list.appendChild(p);
    return;
  }
  for (const w of data.worlds) list.appendChild(worldRow(w));
}

function renderHostFix(hf, suggested) {
  const box = $("hostfix");
  box.hidden = !(hf && hf.needsFix);
  if (box.hidden) return;
  const sel = $("hostfix-candidate");
  sel.innerHTML = "";
  if (suggested && suggested.uid) {
    const o = document.createElement("option");
    o.value = suggested.uid;
    o.textContent = `⚡ 내 Steam 계정 자동 감지 (${suggested.steamID} → ${suggested.uid.slice(0, 8)}…) — 접속·임시 캐릭터 불필요`;
    sel.appendChild(o);
  }
  for (const c of hf.candidates || []) {
    const o = document.createElement("option");
    o.value = c.id;
    const who = c.name ? `${c.name} (Lv.${c.level})` : "(이름 미확인)";
    o.textContent = `${who} — ${c.id.slice(0, 8)}… · ${new Date(c.modTime).toLocaleString()}`;
    sel.appendChild(o);
  }
  if (!sel.options.length) {
    const o = document.createElement("option");
    o.value = "";
    o.textContent = "(후보 없음 — 아래에 SteamID64를 직접 입력하세요)";
    sel.appendChild(o);
  }
}

$("btn-fixbuildings").onclick = async () => {
  const ws = $("world-state");
  const sel = $("fixbuildings-owner");
  if (!sel.value) {
    ws.textContent = "베이스 주인이 될 캐릭터를 선택하세요.";
    return;
  }
  const who = sel.options[sel.selectedIndex].textContent;
  if (!confirm(`옛 ID로 남은 건물의 주인을 ${who} 으로 되돌립니다.\n월드는 자동 백업됩니다. 진행할까요?`)) return;
  try {
    await api("/api/worlds/fixbuildings", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ newGuid: sel.value }),
    });
    $("world-log").hidden = false;
    refreshStatus();
    pollLogs();
  } catch (e) {
    ws.textContent = "오류: " + e.message;
    ws.style.color = "var(--stop)";
  }
};

$("btn-hostfix-steam").onclick = async () => {
  const ws = $("world-state");
  const sid = $("hostfix-steamid").value.trim();
  if (!sid) {
    ws.textContent = "SteamID64를 입력하세요 (steamcommunity.com 프로필 주소의 17자리 숫자).";
    return;
  }
  if (!confirm(`SteamID ${sid}의 계정으로 호스트 캐릭터를 이어받습니다.\n월드는 자동 백업됩니다. 진행할까요?`)) return;
  try {
    await api("/api/worlds/fixhost", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ steamID: sid }),
    });
    $("world-log").hidden = false;
    refreshStatus();
    pollLogs();
  } catch (e) {
    ws.textContent = "오류: " + e.message;
    ws.style.color = "var(--stop)";
  }
};

$("btn-hostfix").onclick = async () => {
  const ws = $("world-state");
  const id = $("hostfix-candidate").value;
  if (!id) {
    ws.textContent = "이어받을 ID가 없습니다 — 먼저 서버에 접속해 임시 캐릭터를 만드세요.";
    return;
  }
  if (!confirm(`캐릭터 ID ${id}(으)로 호스트 캐릭터를 이어받습니다.\n월드는 자동 백업됩니다. 진행할까요?`)) return;
  try {
    await api("/api/worlds/fixhost", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ newGuid: id }),
    });
    $("world-log").hidden = false;
    refreshStatus();
    pollLogs();
  } catch (e) {
    ws.textContent = "오류: " + e.message;
    ws.style.color = "var(--stop)";
  }
};

function worldRow(w) {
  const row = document.createElement("div");
  row.className = "world-row";

  const info = document.createElement("div");
  info.className = "world-info";
  const line = document.createElement("div");
  const badge = document.createElement("span");
  badge.className = "badge " + w.source;
  badge.textContent = w.source === "coop" ? "내 PC 협동" : "서버";
  const id = document.createElement("code");
  id.textContent = w.id;
  id.title = w.path;
  line.append(badge, " ", id);
  if (w.active) {
    const act = document.createElement("span");
    act.className = "badge active";
    act.textContent = "사용 중";
    line.append(" ", act);
  }
  const help = document.createElement("div");
  help.className = "help";
  const date = w.modTime ? new Date(w.modTime).toLocaleString() : "";
  help.textContent = `${date} · ${Math.round(w.sizeMB)}MB · 플레이어 ${w.players}명` +
    (w.hasWorldOption ? " · 자체 게임 설정 포함" : "");
  info.append(line, help);

  const btn = document.createElement("button");
  btn.className = "btn";
  btn.textContent = w.source === "server" ? "이 월드 사용" : "가져오기";
  btn.disabled = w.active || (lastStatus && (lastStatus.busy || lastStatus.running));
  btn.onclick = () => importWorld(w.path);

  row.append(info, btn);
  return row;
}

async function importWorld(path) {
  const ws = $("world-state");
  try {
    await api("/api/worlds/import", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path, keepWorldOption: $("world-keep").checked }),
    });
    $("world-log").hidden = false;
    refreshStatus();
    pollLogs();
  } catch (e) {
    ws.textContent = "오류: " + e.message;
    ws.style.color = "var(--stop)";
  }
}

$("btn-world-import").onclick = () => {
  const p = $("world-path").value.trim();
  if (!p) {
    $("world-state").textContent = "월드 폴더 경로를 입력하세요.";
    return;
  }
  importWorld(p);
};

// ---- install progress -------------------------------------------------------

// SteamCMD phase names, translated for the progress bar.
const PHASE_KO = {
  "verifying install": "설치 파일 검증",
  "verifying update": "업데이트 검증",
  "downloading": "다운로드",
  "preallocating": "디스크 공간 할당",
  "committing": "마무리",
};

// installProgress extracts the latest progress from SteamCMD's output, e.g.
// " Update state (0x61) downloading, progress: 71.76 (92281301 / 128606066)".
function installProgress(text) {
  if (/Success! App '\d+' fully installed/.test(text)) {
    return { label: "완료", pct: 100, done: true };
  }
  const re = /Update state \(0x[0-9a-fA-F]+\) ([a-z][a-z ]*), progress: ([0-9.]+)/g;
  let m, last = null;
  while ((m = re.exec(text))) {
    if (m[1] === "unknown") continue; // trailing (0x0) marker resets to 0 — not real progress
    last = m;
  }
  if (!last) return null;
  return { label: PHASE_KO[last[1]] || last[1], pct: Math.min(100, parseFloat(last[2])), done: false };
}

function renderProgress(p) {
  const box = $("install-progress");
  if (!p) { box.hidden = true; return; }
  box.hidden = false;
  const fill = $("install-progress-fill");
  fill.style.width = p.pct + "%";
  fill.classList.toggle("done", p.done);
  $("install-progress-text").textContent = `${p.label} ${p.pct.toFixed(1)}%`;
}

// ---- logs ------------------------------------------------------------------

// setLog replaces a log pane's text, keeping it pinned to the newest lines
// unless the user has scrolled up to read older output.
function setLog(el, text) {
  const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
  el.hidden = false;
  el.textContent = text;
  if (nearBottom) el.scrollTop = el.scrollHeight;
}

async function pollLogs() {
  try {
    const { install, world, server } = await api("/api/logs");
    if (install) {
      setLog($("install-log"), install);
      const failed = lastStatus && !lastStatus.busy && lastStatus.jobError;
      renderProgress(failed ? null : installProgress(install));
    }
    if (world) setLog($("world-log"), world);
    if (server) setLog($("server-log"), server);
  } catch (_) {}
}

// ---- boot ------------------------------------------------------------------

loadSettings().catch((e) => console.error(e));
loadWorlds();
refreshStatus();
setInterval(refreshStatus, 3000);
setInterval(pollLogs, 2000);
