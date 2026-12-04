'use strict';

const $ = id => document.getElementById(id);
let token = '';
let runName = '';
let selection = 0;
let loading = false;
let modes = [];
let zones = [];
let connected = false;
let metrics = {};

async function api(path, body) {
  const headers = token ? {Authorization: 'Bearer ' + token} : {};
  if (body !== undefined) headers['Content-Type'] = 'text/yaml';
  const response = await fetch('/api/' + path, {headers, method: body === undefined ? 'GET' : 'POST', body});
  if (!response.ok) {
    if (response.status === 401) throw new Error('Enter the UI access token to connect.');
    const data = await response.json();
    throw new Error(data.error);
  }
  return response.headers.get('Content-Type').includes('application/json') ? response.json() : response.text();
}

function status(id, text, error = false) {
  $(id).textContent = text;
  $(id).classList.toggle('error', error);
}

function options(id, values) {
  $(id).replaceChildren(...values.map(value => new Option(value, value)));
}

async function connect() {
  selection++;
  modes = [];
  zones = [];
  connected = false;
  $('mode').hidden = $('mode-label').hidden = true;
  $('validate').disabled = $('launch').disabled = true;
  runName = '';
  $('selected').textContent = 'Select a run';
  $('jobs').hidden = true;
  $('logs').textContent = '';
  $('runs').replaceChildren();
  options('pods', []);
  metrics = {};
  charts();
  try {
    const info = await api('info');
    zones = info.zones || [];
    if (info.kubernetes) modes.push(new Option('Kubernetes', 'kubernetes'));
    if (info.local) modes.push(new Option('This process', 'local'));
    $('mode').replaceChildren(...modes);
    $('mode').hidden = $('mode-label').hidden = modes.length < 2;
    updateLaunchLabel();
    options('presets', await api('scenarios'));
    if (!$('scenario').value && $('presets').value) await loadScenario();
    $('validate').disabled = false;
    $('launch').disabled = !modes.length;
    connected = true;
    status('validation', '');
    await refreshRuns();
  } catch (error) { status('validation', error.message, true); }
}

async function loadScenario() {
  try {
    $('scenario').value = await api('scenarios/' + encodeURIComponent($('presets').value));
    status('validation', '');
  } catch (error) { status('validation', error.message, true); }
}

function updateLaunchLabel() {
  $('launch').textContent = $('mode').value === 'local' ? 'Run in process' :
    zones.length ? 'Launch in ' + zones.length + (zones.length === 1 ? ' zone' : ' zones') : 'Launch Job';
  $('launch').title = $('mode').value === 'kubernetes' ? zones.join(', ') : '';
}

async function submit(launch) {
  $('validate').disabled = $('launch').disabled = true;
  try {
    const path = (launch ? 'runs' : 'validate') + '?mode=' + ($('mode').value || 'preview');
    const value = await api(path, $('scenario').value);
    status('validation', launch ? 'Created ' + value.name : 'Valid scenario: ' + value.name);
    if (launch) {
      await selectRun(value);
      await refreshRuns();
    }
  } catch (error) { status('validation', error.message, true); }
  finally {
    $('validate').disabled = false;
    $('launch').disabled = !modes.length;
  }
}

async function refreshRuns() {
  if (!connected) return;
  if (!modes.length) {
    status('run-status', 'Enable an execution mode to launch runs.');
    return;
  }
  try {
    const runs = await api('runs');
    $('runs').replaceChildren(...runs.map(run => {
      const row = document.createElement('tr');
      const button = document.createElement('button');
      button.textContent = run.name;
      button.title = run.scenario;
      if (run.name === runName) button.setAttribute('aria-current','true');
      button.onclick = async () => { await selectRun(run); await refreshRuns(); };
      row.insertCell().append(button);
      const badge = document.createElement('span');
      badge.className = 'badge';
      badge.dataset.state = badge.textContent = run.status;
      row.insertCell().append(badge);
      row.insertCell().textContent = new Date(run.created).toLocaleString();
      return row;
    }));
    status('run-status', runs.length ? '' : 'No runs yet.');
  } catch (error) { status('run-status', error.message, true); }
}

async function selectRun(run) {
  runName = run.name;
  selection++;
  $('selected').textContent = run.name;
  $('jobs').textContent = (run.jobs || []).join(' · ');
  $('jobs').hidden = !run.jobs?.length;
  $('cpu-unit').textContent = run.mode === 'local' ? 'Go estimate, cores' : 'cores';
  $('memory-unit').textContent = run.mode === 'local' ? 'Go runtime, MiB' : 'MiB';
  status('metrics-status', '');
  $('logs').textContent = '';
  options('pods', []);
  metrics = {};
  charts();
  await refreshDetails();
}

async function loadLogs(ticket = selection) {
  const pod = $('pods').value;
  if (!runName || !pod) return;
  try {
    const log = await api('runs/' + encodeURIComponent(runName) + '/logs/' + encodeURIComponent(pod));
    if (ticket === selection && $('pods').value === pod) $('logs').textContent = log;
  } catch (error) {
    if (ticket === selection && $('pods').value === pod) $('logs').textContent = error.message;
  }
}

async function refreshDetails() {
  if (!runName) return;
  const ticket = selection, path = 'runs/' + encodeURIComponent(runName);
  try {
    const pods = await api(path + '/pods');
    if (ticket !== selection) return;
    const previous = $('pods').value;
    options('pods', pods);
    if (pods.includes(previous)) $('pods').value = previous;
    if (!pods.length) $('logs').textContent = 'Waiting for a log source.';
    await Promise.all([loadLogs(ticket), (async () => {
      const value = await api(path + '/metrics');
      if (ticket !== selection) return;
      metrics = value;
      charts();
      status('metrics-status', Object.values(metrics).some(rows => rows?.some(row => row.values.length)) ? '' : 'Waiting for metric samples.');
    })()]);
  } catch (error) { if (ticket === selection) status('metrics-status', error.message, true); }
}

function charts() {
  const style = getComputedStyle(document.documentElement);
  const color = key => style.getPropertyValue(key).trim();
  const colors = [color('--blue'), color('--jade'), color('--red')];
  const signals = [...new Set(['generated','scheduled','dropped'].flatMap(key => (metrics[key] || []).map(row => row.metric.signal)))].filter(Boolean).sort();
  const previous = $('signal').value;
  options('signal', signals);
  if (signals.includes(previous)) $('signal').value = previous;
  $('signal').disabled = signals.length <= 1;
  const draw = (id, keys, divisor) => {
    const canvas = $(id);
    const w = canvas.clientWidth, h = canvas.clientHeight, dpr = devicePixelRatio;
    if (!w || !h) return;
    canvas.width = w * dpr; canvas.height = h * dpr;
    const ctx = canvas.getContext('2d');
    ctx.scale(dpr,dpr);
    const groups = keys.flatMap((key,i) => (metrics[key] || []).filter(row => id !== 'traffic' || row.metric.signal === $('signal').value).map(row => ({
      color: colors[i], points: row.values.map(([time,value]) => [time,Number(value)/divisor]),
    })));
    const points = groups.flatMap(group => group.points.filter(([,v]) => Number.isFinite(v)));
    ctx.fillStyle = color('--muted');
    ctx.font = '10px system-ui';
    if (!points.length) { ctx.fillText('No samples',8,20); return; }
    const min = Math.min(...points.map(([t])=>t)), max = Math.max(...points.map(([t])=>t));
    const top = Math.max(...points.map(([,v])=>v), .001);
    const left = 38, right = w-10, bottom = h-20;
    ctx.strokeStyle = color('--chart-grid');
    for (let i=0;i<=4;i++) {
      const y=10+(bottom-10)*i/4;
      ctx.beginPath(); ctx.moveTo(left,y); ctx.lineTo(right,y); ctx.stroke();
      ctx.fillText(Number((top*(1-i/4)).toPrecision(3)).toString(),2,y+3);
    }
    for (const group of groups) {
      ctx.strokeStyle=group.color; ctx.lineWidth=1.5; ctx.beginPath();
      let previous=0;
      for (const [t,v] of group.points) {
        if (!Number.isFinite(v)) { previous=0; continue; }
        const x=left+(right-left)*(t-min)/Math.max(1,max-min), y=bottom-(bottom-10)*v/top;
        if (previous && t-previous<=30) ctx.lineTo(x,y);
        else { ctx.moveTo(x-1,y); ctx.lineTo(x+1,y); ctx.moveTo(x,y); }
        previous=t;
      }
      ctx.stroke();
    }
    ctx.fillText(new Date(min*1000).toLocaleTimeString(),left,h-4);
    if (right-left>125) ctx.fillText(new Date(max*1000).toLocaleTimeString(),right-58,h-4);
  };
  draw('traffic',['generated','scheduled','dropped'],1);
  draw('cpu',['cpu'],1);
  draw('memory',['memory'],1024*1024);
}

$('auth').onsubmit = event => { event.preventDefault(); token = $('token').value; void connect(); };
$('presets').onchange = loadScenario;
$('mode').onchange = updateLaunchLabel;
$('validate').onclick = () => submit(false);
$('launch').onclick = () => submit(true);
$('refresh').onclick = async () => { await refreshRuns(); await refreshDetails(); };
$('pods').onchange = () => loadLogs();
$('signal').onchange = charts;
addEventListener('resize',charts);
setInterval(async () => {
  if (loading || document.hidden) return;
  loading = true;
  try { await refreshRuns(); await refreshDetails(); } finally { loading = false; }
}, 5000);
void connect();
