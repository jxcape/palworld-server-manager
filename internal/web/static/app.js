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

  $("install-spinner").hidden = !s.busy;
  const st = $("install-state");
  if (s.busy) {
    st.textContent = "설치/업데이트 진행 중… (처음 설치는 수 분 걸립니다)";
    st.style.color = "";
  } else if (s.jobError) {
    st.textContent = "오류: " + s.jobError;
    st.style.color = "var(--stop)";
    renderProgress(null);
  } else if (s.jobName === "install") {
    st.textContent = "완료";
    st.style.color = "var(--go)";
  } else {
    st.textContent = "";
  }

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
    const { install, server } = await api("/api/logs");
    if (install) {
      setLog($("install-log"), install);
      const failed = lastStatus && !lastStatus.busy && lastStatus.jobError;
      renderProgress(failed ? null : installProgress(install));
    }
    if (server) setLog($("server-log"), server);
  } catch (_) {}
}

// ---- boot ------------------------------------------------------------------

loadSettings().catch((e) => console.error(e));
refreshStatus();
setInterval(refreshStatus, 3000);
setInterval(pollLogs, 2000);
