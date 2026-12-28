// Starts the page and handles what belongs to the whole window.
import { backend, closeWindow, onCloseAsked } from './backend.js';
import { $, confirm, h, icon, iconButton } from './dom.js';
import * as foot from './foot.js';
import { search } from './search.js';
import * as servers from './servers.js';
import { showSettings, sizes } from './settings.js';
import { changed, onChange, set, settings, state, timeLeft } from './state.js';
import * as tabs from './tabs.js';
import { account, signIn } from './vault.js';

const vault = h('button', { id: 'vault', onclick: () => state.vault.signedIn ? account() : signIn() });
const toggleSide = () => { document.body.classList.toggle('wide'); tabs.focused()?.focus(); };
$('#top').append(
  iconButton('sidebar', 'Hide or show the servers (Ctrl+Shift+B)', toggleSide),
  h('span', { class: 'brand' }, icon('bolt'), 'zapssh'),
  h('button', { id: 'find', onclick: search }, icon('search'), h('span', { class: 'clip' }, 'Search servers or type user@host'), h('kbd', {}, 'Ctrl+Shift+K')),
  vault,
  iconButton('gear', 'Settings', showSettings));

const drawVault = () => {
  const { signedIn, user } = state.vault;
  vault.className = signedIn ? 'in' : '';
  vault.replaceChildren(icon('lock'), signedIn ? 'Vault' : 'Sign in to Vault', signedIn ? h('small', {}, [user, timeLeft() && timeLeft() + ' left'].filter(Boolean).join(' · ')) : '');
};

let look;
onChange(() => {
  drawVault();
  if (settings.theme === 'system') delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = settings.theme;
  document.documentElement.style.setProperty('--ui', settings.interface);
  const now = [settings.theme, settings.fontSize, settings.interface, settings.screenReader].join();
  if (look && look !== now) tabs.restyle();
  look = now;
});
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => tabs.restyle());

servers.start();
tabs.start({ search, edit: servers.edit, actions: servers.actions });
foot.start();
changed();
servers.refresh();

setInterval(async () => {
  if (state.vault.signedIn && state.vault.expires && Date.now() >= state.vault.expires) {
    Object.assign(state, await backend.state()); // the login ended
    changed();
  } else {
    drawVault();
  }
}, 30000);

const textSize = (by) => {
  const i = sizes.indexOf(settings.fontSize);
  set('fontSize', by ? sizes[Math.max(0, Math.min(sizes.length - 1, i + by))] : 14);
};

// The programs on a server need nearly every key, so these all use Shift with
// Ctrl, or keys that shells do not use.
const shortcuts = {
  'ctrl+shift+k': search,
  'ctrl+shift+n': () => servers.edit(),
  'ctrl+shift+d': () => tabs.split(false),
  'ctrl+shift+w': () => tabs.closePane(),
  'ctrl+shift+b': toggleSide,
  'ctrl+shift+e': () => { document.body.classList.remove('wide'); $('#filter').focus(); },
  'ctrl+shift+h': tabs.goHome,
  'ctrl+shift+c': () => tabs.copy(),
  'ctrl+shift+v': () => tabs.paste(),
  'ctrl+tab': () => tabs.next(1),
  'ctrl+shift+tab': () => tabs.next(-1),
  'ctrl++': () => textSize(1),
  'ctrl+=': () => textSize(1),
  'ctrl+-': () => textSize(-1),
  'ctrl+0': () => textSize(0),
};

addEventListener('keydown', (e) => {
  const key = (e.ctrlKey ? 'ctrl+' : '') + (e.altKey ? 'alt+' : '') + (e.shiftKey ? 'shift+' : '') + e.key.toLowerCase();
  const inSession = !!e.target.closest?.('.screen');
  const stop = () => { e.preventDefault(); e.stopPropagation(); };
  if (!document.querySelector('dialog[open]')) {
    const tab = key.match(/^alt\+([1-9])$/);
    if (tab && tabs.go(tab[1] - 1)) return stop();
    if (key === 'ctrl+k' && !inSession) return stop(), search();
    // With text marked, Ctrl+C copies it, as elsewhere on Windows.
    if (key === 'ctrl+c' && inSession && tabs.copy()) return stop();
    if (shortcuts[key]) return stop(), shortcuts[key]();
  } else if (shortcuts[key] && !/\+(c|v|tab)$/.test(key)) {
    return stop();
  }
  // Reloading the page would end every session.
  if (!inSession && /^(f5|ctrl\+f5|ctrl\+(shift\+)?r|ctrl\+p|ctrl\+f|ctrl\+g|f3|f7|alt\+arrowleft|alt\+arrowright)$/.test(key)) stop();
}, true);

addEventListener('contextmenu', (e) => {
  if (e.target.closest('input')) return; // with its own Copy and Paste
  e.preventDefault();
  if (e.target.closest('.screen')) tabs.paste();
});
for (const type of ['dragover', 'drop']) addEventListener(type, (e) => e.preventDefault()); // or a dropped file would replace the page

let asking = false;
onCloseAsked(async () => {
  if (asking) return;
  asking = true;
  const n = tabs.allRunning();
  if (!n || await confirm(n > 1 ? `Close ${n} open sessions?` : 'Close the open session?', 'Programs running there will stop.', 'Close zapssh', true, 'Stay')) closeWindow();
  asking = false;
});
