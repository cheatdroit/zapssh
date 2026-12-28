// Settings of the window.
import { dialog, h, keepFocus } from './dom.js';
import { set, settings, state, title } from './state.js';

export const sizes = [11, 12, 13, 14, 15, 16, 18, 20, 24];

const keys = [
  ['Ctrl+Shift+K', 'Search, or connect to a server'],
  ['Ctrl+Shift+N', 'Add a server'],
  ['Ctrl+Shift+H', 'Home'],
  ['Ctrl+Shift+E', 'Go to the server list'],
  ['Alt+1 to Alt+9', 'Go to a tab'],
  ['Ctrl+Tab', 'Next tab'],
  ['Ctrl+Shift+D', 'Split the tab'],
  ['Ctrl+Shift+W', 'Close the session'],
  ['Ctrl+Shift+C / V', 'Copy and paste'],
  ['Ctrl+Shift+B', 'Hide or show the servers'],
  ['Ctrl+Plus / Minus', 'Text size'],
];

const zooms = { 1: 'Normal', 1.1: 'Large', 1.25: 'Larger', 1.5: 'Largest' };

export function showSettings() {
  const choose = (name, options, label = String) => {
    const el = h('div', { class: 'segments', role: 'group' });
    const draw = () => keepFocus(el, () => el.replaceChildren(...options.map((o) =>
      h('button', { type: 'button', class: settings[name] === o && 'on', 'data-key': String(o), 'aria-pressed': String(settings[name] === o), onclick: () => { set(name, o); draw(); } }, label(o)))));
    draw();
    return el;
  };
  const line = (name, hint, control) => h('div', { class: 'setting' }, h('div', {}, h('b', {}, name), hint && h('small', {}, hint)), control);
  const toggle = (id, name, hint) => h('label', { class: 'setting' }, h('div', {}, h('b', {}, name), h('small', {}, hint)),
    h('input', { type: 'checkbox', role: 'switch', class: 'switch', id: 'set-' + id, checked: settings[id], onchange: (e) => set(id, e.target.checked) }));
  const pages = {
    Appearance: [
      line('Theme', '', choose('theme', ['system', 'light', 'dark'], title)),
      line('Interface size', 'Menus, buttons and lists', choose('interface', Object.keys(zooms).map(Number).sort(), (z) => zooms[z])),
      line('Terminal text size', 'Also Ctrl+Plus and Ctrl+Minus', choose('fontSize', sizes.filter((n) => n < 20))),
    ],
    Sessions: [
      toggle('monitor', 'Show how busy the server is', 'Processor, memory, network and disks at the bottom. Needs a Linux server, and opens a second connection to it.'),
      toggle('screenReader', 'Screen reader support', 'Lets a screen reader read the terminal. Large output is slower with it.'),
      h('p', { class: 'dim' }, 'Marking text copies it and the right mouse button pastes. Ctrl+click opens a link.'),
    ],
    Keyboard: [h('dl', { class: 'keys' }, keys.map(([k, what]) => [h('dt', {}, what), h('dd', {}, h('kbd', {}, k))]))],
  };
  const body = h('div', { class: 'page' }), bar = h('div', { class: 'segments wide', role: 'group', 'aria-label': 'Settings' });
  const show = (page) => {
    keepFocus(bar, () => bar.replaceChildren(...Object.keys(pages).map((p) =>
      h('button', { type: 'button', class: p === page && 'on', 'data-key': p, 'aria-pressed': String(p === page), onclick: () => show(p) }, p))));
    body.replaceChildren(...pages[page]);
  };
  show('Appearance');
  return dialog('Settings', [
    bar, body,
    h('div', { class: 'row end' }, h('span', { class: 'dim grow' }, `zapssh ${state.version}`), h('button', { class: 'btn main', autofocus: true }, 'Done')),
  ]);
}
