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

function renderStatus(s) {
  const pi = $("pill-install");
  pi.textContent = s.installed ? "설치됨" : "미설치";
  pi.className = "pill " + (s.installed ? "on" : "off");

  const pr = $("pill-run");
  pr.textContent = s.busy ? "작업 중…" : s.running ? `실행 중 (pid ${s.pid})` : "정지됨";
  pr.className = "pill " + (s.running ? "on" : "off");

  $("btn-install").disabled = s.busy;
  $("btn-start").disabled = s.busy || s.running || !s.installed;
  $("btn-stop").disabled = s.busy || !s.running;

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
    $("install-state").textContent = "설치 진행 중…";
    pollLogs();
  } catch (e) { $("install-state").textContent = "오류: " + e.message; }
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

// ---- logs ------------------------------------------------------------------

async function pollLogs() {
  try {
    const { install, server } = await api("/api/logs");
    if (install) { $("install-log").hidden = false; $("install-log").textContent = install; }
    if (server) { $("server-log").hidden = false; $("server-log").textContent = server; }
  } catch (_) {}
}

// ---- boot ------------------------------------------------------------------

loadSettings().catch((e) => console.error(e));
refreshStatus();
setInterval(refreshStatus, 3000);
setInterval(pollLogs, 2000);
