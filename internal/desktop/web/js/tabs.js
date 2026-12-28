// Tabs hold sessions, up to four beside each other.
import { pasteText, copyText } from './backend.js';
import { $, confirm, h, icon, iconButton, toast } from './dom.js';
import { Pane, cleanPaste } from './pane.js';
import { address, changed, color, isPersonal, onChange, state } from './state.js';
import { signIn } from './vault.js';

const most = 4;
let tabs = [];
let current = null;
let everywhere = false; // typing goes to every pane of the tab

const actions = {
  changed: () => changed(),
  focused: (pane) => {
    const t = tabs.find((t) => t.panes.includes(pane));
    if (!t || t.focus === pane) return;
    t.focus = pane;
    changed();
  },
  typed: (pane, input) => peers(pane).forEach((p) => p.type(input)),
  pasted: (pane, text) => paste(text, pane),
  ended: (pane, notes) => {
    remove(pane);
    if (notes.length) toast(notes.join('. '));
  },
  close: (pane) => closePane(pane),
};

const peers = (pane) => everywhere && current?.panes.includes(pane) ? current.panes.filter((p) => p !== pane && p.status !== 'ended') : [];

export const focused = () => current?.focus;
export const isOpen = (id) => tabs.some((t) => t.panes.some((p) => p.server.id === id && p.status === 'ready'));
const running = (panes) => panes.filter((p) => p.status !== 'ended').length;
export const allRunning = () => running(tabs.flatMap((t) => t.panes));

// allowed asks for the Vault login that a shared server needs.
const allowed = async (server) => isPersonal(server) || state.vault.signedIn || !!await signIn(`${server.name} is opened with a login from Vault.`);

export async function open(server) {
  if (!await allowed(server)) return;
  const t = { panes: [], focus: null, rows: false, el: h('div', { class: 'panes' }) };
  tabs.push(t);
  $('#view').append(t.el);
  add(t, server);
}

export async function split(rows, server = focused()?.server) {
  if (!current) return;
  if (current.panes.length >= most) return toast(`A tab holds up to ${most} sessions`);
  if (!await allowed(server)) return;
  current.rows = rows;
  add(current, server);
}

function add(t, server) {
  const pane = new Pane(server, actions);
  t.panes.push(pane);
  t.el.append(pane.el);
  t.focus = pane;
  show(t);
  pane.start();
  pane.focus();
}

function show(t) {
  if (current !== t) everywhere = false;
  current = t;
  for (const x of tabs) {
    x.el.hidden = x !== t;
    x.panes.forEach((p) => { if (p.screen.element) p.visible(x === t); });
  }
  if (t) {
    const n = t.panes.length, one = 'minmax(0, 1fr)';
    t.el.style.gridTemplate = n === most ? `repeat(2, ${one}) / repeat(2, ${one})`
      : t.rows ? `repeat(${n}, ${one}) / ${one}` : `${one} / repeat(${n}, ${one})`;
    t.el.classList.toggle('split', n > 1);
  }
  changed();
  focused()?.focus();
}

function remove(pane) {
  const t = tabs.find((t) => t.panes.includes(pane));
  pane.dispose();
  if (!t) return;
  t.panes = t.panes.filter((p) => p !== pane);
  if (t.panes.length < 2 && t === current) everywhere = false;
  if (t.panes.length) {
    if (t.focus === pane) t.focus = t.panes[0];
    if (t === current) show(t);
    return;
  }
  const i = tabs.indexOf(t);
  t.el.remove();
  tabs.splice(i, 1);
  if (t === current) show(tabs[Math.min(i, tabs.length - 1)] ?? null);
  else changed();
}

export async function closePane(pane = focused()) {
  if (!pane) return;
  if (pane.status === 'ended' || await askClose([pane])) remove(pane);
  else pane.focus();
}

async function closeTab(t) {
  if (running(t.panes) === 0 || await askClose(t.panes)) [...t.panes].forEach(remove);
}

function askClose(panes) {
  const n = running(panes);
  const title = n > 1 ? `Close ${n} sessions?` : `Close the session on ${panes[0].server.name}?`;
  return confirm(title, 'Programs running there will stop.', 'Close', true, 'Keep open');
}

export async function paste(text, pane = focused()) {
  if (!pane || pane.notice) return;
  text ??= await pasteText();
  const to = [pane, ...peers(pane)];
  if (text && (text = await cleanPaste(text, to))) to.forEach((p) => p.paste(text));
  pane.focus();
}

export function copy() {
  const pane = focused();
  if (!pane?.copy()) return false;
  pane.screen.clearSelection();
  return true;
}

export const next = (by) => {
  if (tabs.length) show(tabs[(tabs.indexOf(current) + by + tabs.length) % tabs.length]);
};
export const go = (i) => { if (tabs[i]) show(tabs[i]); return !!tabs[i]; };
export const restyle = () => tabs.forEach((t) => t.panes.forEach((p) => p.restyle()));

function toggleEverywhere() {
  if (!everywhere && (current?.panes.length ?? 0) < 2) return toast('Split the tab first, then type in all its sessions at once');
  everywhere = !everywhere;
  changed();
  focused().focus();
}

// show draws the bar above the sessions and the line below them.
export function start({ search, addServer }) {
  const list = h('div', { class: 'list', role: 'tablist', onwheel: (e) => { list.scrollLeft += e.deltaY; } });
  const right = h('div', { class: 'tools' },
    iconButton('columns', 'Split side by side (Ctrl+Shift+D)', () => split(false)),
    iconButton('rows', 'Split top and bottom', () => split(true)));
  const all = iconButton('everywhere', 'Type in all sessions of this tab at once', toggleEverywhere);
  right.append(all);
  $('#tabs').append(list, iconButton('plus', 'New session (Ctrl+Shift+K)', search), right);

  const empty = h('div', { class: 'empty' });
  $('#view').append(empty);

  onChange(() => {
    list.replaceChildren(...tabs.map((t) => {
      const p = t.focus, more = t.panes.length - 1;
      return h('div', { class: 'tab' + (t === current ? ' on' : ''), color: color(p.server.env), onauxclick: (e) => { if (e.button === 1) closeTab(t); } },
        h('button', { role: 'tab', 'aria-selected': String(t === current), onclick: () => show(t) }, h('i', { class: p.status }), h('span', { class: 'clip' }, p.server.name + (more ? ` + ${more}` : ''))),
        iconButton('close', 'Close ' + p.server.name, () => closeTab(t), { class: 'small' }));
    }));
    list.querySelector('.on')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    tabs.forEach((t) => t.panes.forEach((p) => {
      p.focused = p === focused();
      p.el.classList.toggle('on', p === t.focus);
    }));
    right.hidden = !current;
    all.classList.toggle('on', everywhere);
    all.setAttribute('aria-pressed', String(everywhere));

    empty.hidden = !!current;
    const none = state.servers.length === 0;
    empty.replaceChildren(
      h('h1', {}, none ? 'Add your first server' : 'No open sessions'),
      h('p', {}, none ? "Add one of your own, or sign in to Vault or OpenBao to see your team's servers." : 'Click a server on the left to connect.'),
      h('div', { class: 'row' },
        none && h('button', { class: 'btn main', onclick: addServer }, icon('plus'), 'Add a server'),
        none && !state.vault.signedIn && h('button', { class: 'btn', onclick: () => signIn() }, icon('lock'), 'Sign in')));

    const s = focused()?.server;
    $('#foot').replaceChildren(...(everywhere
      ? [h('span', { class: 'warn' }, 'Typing goes to every session in this tab')]
      : s ? [h('span', { class: 'clip' }, address(s)), s.bastion && h('span', { class: 'clip' }, 'through ' + s.bastion)].filter(Boolean)
        : [h('span', {}, 'zapssh ' + state.version)]));
  });
}

export const copyAddress = (s) => copyText(address(s)).then(() => toast('Address copied'));
