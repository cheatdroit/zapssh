// Tabs hold sessions, up to four beside each other.
import { pasteText, copyText } from './backend.js';
import { $, arrows, confirm, h, icon, iconButton, keepFocus, menu, toast } from './dom.js';
import { Pane, cleanPaste } from './pane.js';
import * as home from './home.js';
import { address, changed, color, isPersonal, onChange, remember, state, title } from './state.js';
import { signIn } from './vault.js';

const most = 4;
const words = { connecting: 'connecting', ready: 'connected', ended: 'ended' };
let tabs = [];
let current = null;
let toAll = false; // typing goes to every pane of the tab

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

const peers = (pane) => toAll && current?.panes.includes(pane) ? current.panes.filter((p) => p !== pane && p.status !== 'ended') : [];

export const focused = () => current?.focus;
export const everywhere = () => toAll;
export const isOpen = (id) => tabs.some((t) => t.panes.some((p) => p.server.id === id && p.status === 'ready'));
const running = (panes) => panes.filter((p) => p.status !== 'ended').length;
export const allRunning = () => running(tabs.flatMap((t) => t.panes));

// allowed asks for the Vault login that a shared server needs.
const allowed = async (server) => isPersonal(server) || state.vault.signedIn || !!await signIn(`${server.name} is opened with a login from Vault.`);

export async function open(server) {
  if (!await allowed(server)) return;
  remember(server);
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
  if (current !== t) toAll = false;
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
  if (t.panes.length < 2 && t === current) toAll = false;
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

export const goHome = () => show(null);
export const next = (by) => {
  if (tabs.length) show(tabs[(tabs.indexOf(current) + by + tabs.length) % tabs.length]);
};
export const go = (i) => { if (tabs[i]) show(tabs[i]); return !!tabs[i]; };
export const restyle = () => tabs.forEach((t) => t.panes.forEach((p) => p.restyle()));

function toggleEverywhere() {
  toAll = !toAll;
  changed();
  focused().focus();
}

// start draws the bar above the sessions.
export function start({ search, edit, actions: more }) {
  const list = h('div', { class: 'list', role: 'tablist', onkeydown: arrows('[role=tab]', 'ArrowLeft', 'ArrowRight'), onwheel: (e) => { list.scrollLeft += e.deltaY; } });
  const all = h('button', { class: 'tool', id: 'all', title: 'What you type goes to every session in this tab', onclick: toggleEverywhere }, icon('everywhere'), 'Type in all');
  const divide = h('button', {
    class: 'tool', id: 'split', 'aria-haspopup': 'menu', title: 'Open another session beside this one',
    onclick: () => {
      const r = divide.getBoundingClientRect();
      menu(r.right - 210, r.bottom + 4, [
        ['columns', 'Side by side', () => split(false)],
        ['rows', 'Top and bottom', () => split(true)],
      ]);
    },
  }, icon('columns'), 'Split', icon('down'));
  const right = h('div', { class: 'tools' }, all, divide);
  const start = h('button', { class: 'tool', id: 'home', title: 'Favourites and recent servers', onclick: goHome }, icon('home'), 'Home');
  $('#tabs').append(start, list, iconButton('plus', 'New session (Ctrl+Shift+K)', search), right);

  const empty = h('div', { class: 'home' });
  $('#view').append(empty);

  onChange(() => {
    start.classList.toggle('on', !current);
    keepFocus(list, () => list.replaceChildren(...tabs.map((t, i) => {
      const p = t.focus, others = t.panes.length - 1;
      return h('div', { class: 'tab' + (t === current ? ' on' : ''), color: color(p.server.env), onauxclick: (e) => { if (e.button === 1) closeTab(t); } },
        h('button', { role: 'tab', 'data-key': String(i), 'aria-selected': String(t === current), title: `${p.server.name}: ${words[p.status]}`, onclick: () => show(t) },
          h('i', { class: p.status, role: 'img', 'aria-label': words[p.status] }), h('span', { class: 'clip' }, p.server.name + (others ? ` + ${others}` : '')), h('small', {}, title(p.server.env))),
        iconButton('close', 'Close ' + p.server.name, () => closeTab(t), { class: 'small' }));
    })));
    list.querySelector('.on')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    tabs.forEach((t) => t.panes.forEach((p) => {
      p.focused = p === focused();
      p.el.classList.toggle('on', p === t.focus);
    }));
    right.hidden = !current;
    all.hidden = !(current?.panes.length > 1);
    all.classList.toggle('on', toAll);
    all.setAttribute('aria-pressed', String(toAll));

    empty.hidden = !!current;
    if (!current) home.draw(empty, { open, edit, more, signIn });
  });
}

export const copyAddress = (s) => copyText(address(s)).then(() => toast('Address copied'));
