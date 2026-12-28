// The search box over everything: find a server, or type user@host.
import { h, icon } from './dom.js';
import { address, picture, state } from './state.js';
import { edit, matches } from './servers.js';
import { showSettings } from './settings.js';
import * as tabs from './tabs.js';

export function search() {
  if (document.querySelector('dialog[open]')) return;
  let at = 0, found = [];
  const pick = (i) => { el.close(); found[i]?.[3](); };
  const results = h('div', { class: 'results' });
  const input = h('input', {
    id: 'search', placeholder: 'Type a server name, or user@host for a new one', 'aria-label': 'Search', autocomplete: 'off', spellcheck: 'false',
    oninput: () => { at = 0; draw(); },
    onkeydown: (e) => {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') at = Math.max(0, Math.min(found.length - 1, at + (e.key === 'ArrowDown' ? 1 : -1)));
      else if (e.key === 'Enter') return e.preventDefault(), pick(at);
      else return;
      e.preventDefault();
      draw();
    },
  });
  const draw = () => {
    const text = input.value.trim();
    found = state.servers.filter((s) => matches(s, text)).slice(0, 100).map((s) => [picture(s), s.name, `${s.env} · ${address(s)}`, () => tabs.open(s)]);
    const direct = text.match(/^([^@\s]+)@([^@\s:]+)(?::(\d+))?$/);
    if (direct) {
      const [, user, host, port] = direct;
      found.push(['plus', `Add ${text}`, 'new server', () => edit(null, { name: host, host, user, port: Number(port) || 22 })]);
    }
    found.push(...[
      ['plus', 'Add a server', 'Ctrl+Shift+N', () => edit()],
      ['gear', 'Settings', '', showSettings],
    ].filter(([, label]) => label.toLowerCase().includes(text.toLowerCase())));
    results.replaceChildren(...found.map(([pic, label, note], i) =>
      h('button', { class: i === at && 'on', onclick: () => pick(i) }, icon(pic), h('span', { class: 'clip' }, label), h('small', { class: 'clip' }, note))));
    if (!found.length) results.append(h('p', { class: 'dim' }, 'Nothing found. Type user@host to add a new server.'));
    results.querySelector('.on')?.scrollIntoView({ block: 'nearest' });
  };
  const el = h('dialog', {
    class: 'search', 'aria-label': 'Search',
    onclick: (e) => { if (e.target === el) el.close(); },
    onclose: () => { el.remove(); tabs.focused()?.focus(); },
  }, input, results);
  draw();
  document.body.append(el);
  el.showModal();
  input.focus();
}
