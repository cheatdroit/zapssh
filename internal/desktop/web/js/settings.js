// Settings of the window.
import { dialog, h } from './dom.js';
import { set, settings, state, title } from './state.js';

export const sizes = [11, 12, 13, 14, 15, 16, 18, 20, 24];

const keys = [
  ['Ctrl+Shift+K', 'Search, or connect to a server'],
  ['Ctrl+Shift+N', 'Add a server'],
  ['Alt+1 to Alt+9', 'Go to a tab'],
  ['Ctrl+Tab', 'Next tab'],
  ['Ctrl+Shift+D', 'Split the tab'],
  ['Ctrl+Shift+W', 'Close the session'],
  ['Ctrl+Shift+C / V', 'Copy and paste'],
  ['Ctrl+Shift+B', 'Hide or show the servers'],
  ['Ctrl+Plus / Minus', 'Text size'],
];

export function showSettings() {
  const choose = (name, options, label = String) => {
    const el = h('div', { class: 'segments' });
    const draw = () => el.replaceChildren(...options.map((o) =>
      h('button', { type: 'button', class: settings[name] === o && 'on', 'aria-pressed': String(settings[name] === o), onclick: () => { set(name, o); draw(); } }, label(o))));
    draw();
    return el;
  };
  return dialog('Settings', [
    h('fieldset', {}, h('legend', {}, 'Theme'), choose('theme', ['system', 'light', 'dark'], title)),
    h('fieldset', {}, h('legend', {}, 'Terminal text size'), choose('fontSize', sizes.filter((n) => n < 20))),
    h('fieldset', {}, h('legend', {}, 'Show how busy the server is'), choose('monitor', [true, false], (on) => on ? 'On' : 'Off'),
      h('p', { class: 'dim' }, 'Needs a Linux server. zapssh opens a second connection to it for this.')),
    h('fieldset', {}, h('legend', {}, 'Shortcuts'), h('dl', { class: 'keys' }, keys.map(([k, what]) => [h('dt', {}, h('kbd', {}, k)), h('dd', {}, what)]))),
    h('p', { class: 'dim' }, 'In a session, marking text copies it and the right mouse button pastes. Ctrl+click opens a link.'),
    h('div', { class: 'row end' }, h('span', { class: 'dim', style: 'flex: 1' }, `zapssh ${state.version}`), h('button', { class: 'btn main', autofocus: true }, 'Done')),
  ]);
}
