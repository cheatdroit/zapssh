// The line at the bottom: how busy the server of the current session is.
import { Monitor } from './backend.js';
import { $, h, icon } from './dom.js';
import { address, onChange, settings, state } from './state.js';
import * as tabs from './tabs.js';

const monitors = new Map(); // by server
const history = 40; // looks at the processor in its chart

// sync watches a server from the first time its session is in front until its
// last session ends.
function sync() {
  const pane = tabs.focused(), id = pane?.server.id;
  if (settings.monitor && pane?.status === 'ready' && !monitors.has(id)) {
    const m = { cpu: [], stats: null };
    m.connection = new Monitor(id, (stats) => {
      m.stats = stats;
      m.cpu.push(stats.cpu);
      if (m.cpu.length > history) m.cpu.shift();
      if (tabs.focused()?.server.id === id) draw();
    }, () => {
      // It is not tried again while a session is open: the server may refuse.
      m.stats = null;
      draw();
    });
    monitors.set(id, m);
  }
  for (const [id, m] of monitors) {
    if (settings.monitor && tabs.isOpen(id)) continue;
    monitors.delete(id);
    m.connection.close();
  }
}

const round = (n) => n < 10 ? n.toFixed(2) : n < 100 ? n.toFixed(1) : n.toFixed(0);

function size(bytes) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let i = 0;
  for (; bytes >= 1000 && i < units.length - 1; i++) bytes /= 1024;
  return `${i ? round(bytes) : bytes} ${units[i]}`;
}

const speed = (bytes) => `${round(bytes * 8 / 1e6)} Mb/s`;

function since(seconds) {
  const m = Math.floor(seconds / 60), hours = Math.floor(m / 60), days = Math.floor(hours / 24);
  if (days) return days === 1 ? '1 day' : `${days} days`;
  return hours ? `${hours} h ${m % 60} min` : `${m} min`;
}

const level = (percent) => percent >= 90 ? 'high' : percent >= 75 ? 'raised' : '';

function chart(values) {
  const ns = 'http://www.w3.org/2000/svg', svg = document.createElementNS(ns, 'svg'), area = document.createElementNS(ns, 'path');
  svg.setAttribute('class', 'chart');
  svg.setAttribute('viewBox', `0 0 ${history - 1} 100`);
  svg.setAttribute('preserveAspectRatio', 'none');
  svg.setAttribute('aria-hidden', 'true');
  const from = history - values.length;
  // Even an idle server shows a thin line, so the chart does not look broken.
  area.setAttribute('d', `M${from} 100` + values.map((v, i) => `L${from + i} ${100 - Math.max(6, v)}`).join('') + `L${history - 1} 100z`);
  svg.append(area);
  return svg;
}

const colors = { server: 'var(--violet)', chip: 'var(--green)', memory: 'var(--green)', up: 'var(--amber)', download: 'var(--blue)', clock: 'var(--violet)', user: 'var(--amber)', disk: 'var(--blue)' };
const item = (name, text, title, props = {}) => h('span', { title, color: colors[name], ...props }, name && icon(name), text);

function load({ stats: s, cpu }, server) {
  const memory = 100 * s.memUsed / s.mem;
  return [
    item('server', s.host, [address(server), server.bastion && 'through ' + server.bastion, s.os].filter(Boolean).join('\n')),
    item('chip', `${Math.round(s.cpu)}%`, 'Processor', { class: 'cpu ' + level(s.cpu) }),
    chart(cpu),
    item('memory', `${size(s.memUsed)} / ${size(s.mem)}`, `Memory: ${Math.round(memory)}% used`, { class: level(memory) }),
    item('up', speed(s.up), 'Network: sent', { class: 'net' }),
    item('download', speed(s.down), 'Network: received', { class: 'net' }),
    item('clock', since(s.uptime), 'Time since the server started'),
    s.users.length > 0 && item('user', s.users.map((u) => u.name + (u.count > 1 ? ` (x${u.count})` : '')).join(', '), 'Logged in'),
    ...s.disks.map((d, i) => {
      const percent = Math.ceil(100 * d.used / d.size);
      return item(!i && 'disk', `${d.mount}: ${percent}%`, `Disk ${d.mount}: ${size(d.used)} of ${size(d.size)} used`, { class: level(percent) });
    }),
  ];
}

function draw() {
  const s = tabs.focused()?.server, m = monitors.get(s?.id), foot = $('#foot');
  const left = foot.scrollLeft;
  foot.classList.toggle('load', !!m?.stats);
  foot.replaceChildren(...[
    tabs.everywhere() && h('span', { class: 'warn' }, 'Typing goes to every session in this tab'),
    ...(m?.stats ? load(m, s)
      : s ? [h('span', {}, address(s)), s.bastion && h('span', {}, 'through ' + s.bastion)]
        : [h('span', {}, 'zapssh ' + state.version)]),
  ].filter(Boolean));
  foot.scrollLeft = left;
}

export function start() {
  $('#foot').addEventListener('wheel', (e) => { $('#foot').scrollLeft += e.deltaY; }, { passive: true });
  onChange(() => { sync(); draw(); });
}
