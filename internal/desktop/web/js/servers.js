// The server list and the form for one server.
import { backend } from './backend.js';
import { $, arrows, cancelButton, confirm, dialog, h, icon, iconButton, keepFocus, menu, message, toast } from './dom.js';
import { address, byID, changed, color, isFavourite, isPersonal, onChange, picture, set, settings, state, title, toggleFavourite } from './state.js';
import * as tabs from './tabs.js';

// refresh shows what is known at once, then asks Vault.
export async function refresh() {
  try {
    Object.assign(state, await backend.state());
    changed();
    const l = await backend.refresh();
    state.vault = l.vault;
    if (l.servers.length || !state.vault.signedIn) state.servers = l.servers;
    if (l.warnings?.length) toast(l.warnings.map(message).join('. '));
  } catch (err) {
    // An empty list is not worth a message: the page says what to do.
    if (state.servers.length || state.vault.signedIn) toast(message(err));
  }
  changed();
}

export const matches = (s, search) => {
  const text = `${s.id} ${s.host} ${s.user}`.toLowerCase();
  return search.toLowerCase().split(/\s+/).every((word) => text.includes(word));
};

export function start() {
  const filter = h('input', {
    id: 'filter', type: 'search', placeholder: 'Filter servers', 'aria-label': 'Filter servers', autocomplete: 'off', spellcheck: 'false',
    oninput: () => draw(),
    onkeydown: (e) => {
      if (e.key === 'Escape') { filter.value = ''; draw(); }
      if (e.key === 'ArrowDown') { e.preventDefault(); list.querySelector('.server button')?.focus(); }
      if (e.key === 'Enter') list.querySelector('.server button')?.click();
    },
  });
  const list = h('div', { id: 'servers', onkeydown: arrows('.fold, .server > button:first-child', 'ArrowUp', 'ArrowDown') });
  $('#side').append(
    h('div', { class: 'head' }, h('h2', {}, 'Servers'), iconButton('refresh', 'Refresh', refresh)),
    filter, list,
    h('button', { class: 'btn', id: 'add', onclick: () => edit() }, icon('plus'), 'Add a server'));

  const row = (s, place = '') => h('div', {
    class: 'server' + (tabs.focused()?.server.id === s.id ? ' on' : '') + (tabs.isOpen(s.id) ? ' open' : ''),
    oncontextmenu: (e) => { e.preventDefault(); actions(s, e.clientX, e.clientY); },
  },
    h('button', { title: `Connect to ${s.name} (${address(s)})`, 'data-key': place + s.id, onclick: () => tabs.open(s) },
      h('span', { class: 'pic', color: color(s.env) }, icon(picture(s))),
      h('span', {}, h('div', { class: 'clip' }, s.name), h('small', { class: 'clip' }, address(s)))),
    iconButton('more', `More for ${s.name}`, (e) => {
      const r = e.currentTarget.getBoundingClientRect();
      actions(s, r.left, r.bottom + 4);
    }, { class: 'small' }));

  const fold = (env) => set('folded', settings.folded.includes(env) ? settings.folded.filter((e) => e !== env) : [...settings.folded, env]);

  const draw = () => keepFocus(list, () => {
    const shown = state.servers.filter((s) => matches(s, filter.value.trim()));
    const envs = [...new Set(shown.map((s) => s.env))].sort((a, b) => (a === 'personal') - (b === 'personal') || a.localeCompare(b));
    const liked = filter.value ? [] : shown.filter(isFavourite);
    list.replaceChildren(liked.length ? h('div', {}, h('h3', {}, icon('star'), 'Favourites'), liked.map((s) => row(s, '*'))) : '', ...envs.map((env) => {
      const its = shown.filter((s) => s.env === env);
      const closed = settings.folded.includes(env) && !filter.value;
      return h('div', { color: color(env) },
        h('button', { class: 'fold', 'data-key': '/' + env, 'aria-expanded': String(!closed), onclick: () => fold(env) }, icon('down'), h('i'), h('span', { class: 'clip' }, title(env)), h('em', {}, String(its.length))),
        closed ? [] : its.map((s) => row(s)));
    }));
    if (!shown.length && state.servers.length) list.append(h('p', {}, 'No server matches.'));
  });
  onChange(draw);
}

export function actions(s, x, y) {
  menu(x, y, [
    ['play', 'Connect', () => tabs.open(s)],
    tabs.focused() && ['columns', 'Open beside this session', () => tabs.split(false, s)],
    ['star', isFavourite(s) ? 'Remove from favourites' : 'Add to favourites', () => toggleFavourite(s)],
    null,
    ['edit', 'Edit', () => edit(s)],
    ['copy', 'Copy address', () => tabs.copyAddress(s)],
    s.auth === 'password' && ['key', 'Forget saved password', () => forget(s)],
    null,
    ['trash', 'Remove', () => remove(s), true],
  ].filter((i) => i !== undefined && i !== false));
}

async function forget(s) {
  try {
    await backend.forget(s.id);
    toast(`The password for ${s.name} is no longer saved`);
  } catch (err) {
    toast(message(err));
  }
}

async function remove(s) {
  const text = isPersonal(s) ? 'This removes it and its saved password from this computer.' : 'This removes it for everyone who uses it.';
  if (!await confirm(`Remove ${s.name}?`, text, 'Remove')) return;
  try {
    await backend.remove(s.id);
    toast(`${s.name} removed`);
  } catch (err) {
    toast(message(err));
  }
  refresh();
}

const logins = {
  certificate: ['certificate', 'Vault certificate', 'No password or key needed'],
  'vault-password': ['lock', 'Vault password', 'Shared by your team'],
  'vault-key': ['key', 'Vault key', 'A private key kept in Vault'],
  password: ['password', 'Password', 'Asked once, then saved'],
  agent: ['key', 'SSH key', 'Your own key or agent'],
};

const text = (props) => h('input', { autocomplete: 'off', autocapitalize: 'off', spellcheck: 'false', ...props });
const field = (label, control, hint) => h('label', { class: 'field' }, label, control, hint && h('small', {}, hint));

function keyFile(props) {
  const input = text(props);
  const browse = h('button', {
    type: 'button', class: 'btn',
    onclick: async () => {
      try {
        input.value = await backend.chooseKeyFile() || input.value;
      } catch (err) {
        toast(message(err));
      }
    },
  }, 'Browse');
  return [input, h('span', { class: 'with' }, input, browse)];
}

// edit shows the form for a server, or for a new one. start has values to
// begin a new one with.
export async function edit(server, start = {}) {
  let s = { env: 'personal', name: '', host: '', user: '', port: 22, auth: '', principal: '', keyFile: '', bastion: '', ...start };
  if (server) {
    try {
      s = await backend.get(server.id); // its latest entry
    } catch (err) {
      return toast(message(err));
    }
  }
  const other = '\n'; // cannot be a name
  const shared = [...new Set(state.servers.filter((x) => !isPersonal(x)).map((x) => x.env))].sort();
  if (!isPersonal(s) && !shared.includes(s.env)) shared.push(s.env);
  const canShare = state.vault.signedIn;

  const name = text({ id: 'server-name', value: s.name, placeholder: 'Same as the address', disabled: !!server });
  const where = h('select', { id: 'server-env', disabled: !!server, onchange: () => settle() },
    h('option', { value: 'personal' }, 'Only on this computer'),
    canShare || server ? shared.map((e) => h('option', { value: e }, `Shared: ${e}`)) : [],
    canShare && !server && h('option', { value: other }, 'Shared: new folder...'));
  where.value = s.env;
  const newEnv = text({ id: 'server-new-env', placeholder: 'staging' });
  const host = text({ id: 'server-host', value: s.host, placeholder: '10.0.1.12 or web.example.com', oninput: () => split() });
  const port = text({ id: 'server-port', type: 'number', min: 1, max: 65535, value: s.port || 22 });
  const user = text({ id: 'server-user', value: s.user, placeholder: 'admin' });
  // split takes apart user@host:port, which is how addresses are often copied.
  const split = () => {
    const m = host.value.trim().match(/^(?:ssh\s+)?([^@\s]+)@([^@\s:]+)(?::(\d+))?$/);
    if (!m || !/[.:]/.test(m[2] + (m[3] ?? '')) && m[2] !== 'localhost') return;
    [, user.value, host.value] = m;
    if (m[3]) port.value = m[3];
  };
  const principal = text({ id: 'server-principal', value: s.principal });
  const password = text({ id: 'server-password', type: 'password', autocomplete: 'new-password' });
  const [ownKey, ownKeyField] = keyFile({ id: 'server-key', value: s.keyFile, placeholder: 'Your default keys, if empty' });
  const [importKey, importKeyField] = keyFile({ id: 'server-import', placeholder: 'Path of a private key file' });
  const passphrase = text({ id: 'server-passphrase', type: 'password', autocomplete: 'new-password' });
  const bastion = h('select', { id: 'server-bastion' });
  const choices = h('div', { class: 'choices', onchange: () => settle() });
  const keep = server ? 'Leave empty to keep the current one.' : '';

  const env = () => where.value === other ? newEnv.value.trim() : where.value;
  const auth = () => choices.querySelector(':checked')?.value;
  const only = {
    certificate: field('Certificate name', principal, 'The principal that the server accepts, such as deploy.'),
    'vault-password': field("The server's password", password, `Stored in Vault for your team. ${keep}`),
    'vault-key': h('div', { class: 'pair' }, field('Private key', importKeyField, `Stored in Vault. ${keep}`), field('Its passphrase', passphrase, 'If it has one.')),
  };
  const ownKeyLabel = field('Key file', ownKeyField);
  const through = field('Connect through', bastion, 'A server to go through first, often called a bastion or jump host.');
  const newEnvLabel = field('Name of the new folder', newEnv);

  // settle fits the form to what is chosen.
  const settle = () => {
    const personal = where.value === 'personal';
    const allowed = personal ? state.personalLogins : state.sharedLogins;
    const chosen = [auth(), s.auth].find((a) => allowed.includes(a)) ?? allowed[0];
    choices.replaceChildren(...allowed.map((a) => {
      const [pic, label, hint] = logins[a] ?? ['key', a, ''];
      return h('label', {}, h('input', { type: 'radio', name: 'auth', value: a, checked: a === chosen }), icon(pic), h('b', {}, label), h('small', {}, hint));
    }));
    for (const [a, el] of Object.entries(only)) el.hidden = a !== chosen;
    ownKeyLabel.hidden = !(personal && chosen === 'agent');
    newEnvLabel.hidden = where.value !== other;
    const by = bastion.value || s.bastion;
    bastion.replaceChildren(h('option', { value: '' }, 'Directly'),
      ...state.servers.filter((x) => x.env === env() && x.name !== s.name && !x.bastion).map((x) => h('option', { value: x.name }, x.name)));
    bastion.value = by;
    if (bastion.selectedIndex < 0) bastion.value = '';
    through.hidden = bastion.options.length < 2;
  };
  settle();

  let id;
  const how = await dialog(server ? `Edit ${s.name}` : 'Add a server', (close) => [
    h('div', { class: 'pair port' }, field('Address', host, !server && 'You can paste user@host:port.'), field('Port', port)),
    h('div', { class: 'pair' }, field('Username', user), field('Name', name)),
    field('Where to keep it', where), newEnvLabel,
    h('fieldset', {}, h('legend', {}, 'How do you log in?'), choices),
    ...Object.values(only), ownKeyLabel,
    through,
    // Enter presses the first button, so that is the main one.
    h('div', { class: 'row end back' },
      server ? [h('button', { class: 'btn main', value: 'save' }, 'Save'), h('button', { class: 'btn', value: 'connect' }, 'Save and connect')]
        : [h('button', { class: 'btn main', value: 'connect' }, 'Save and connect'), h('button', { class: 'btn', value: 'save' }, 'Save')],
      cancelButton(close)),
  ], async (button) => {
    if (!host.value.trim()) throw new Error('enter the address of the server');
    if (!name.value.trim()) name.value = host.value.trim();
    id = await backend.save({
      id: server ? server.id : '', env: env(), name: name.value.trim(), host: host.value.trim(), port: Number(port.value) || 22, user: user.value.trim(),
      auth: auth(), principal: principal.value.trim(), keyFile: ownKey.value.trim(), bastion: bastion.value,
      password: password.value, importKey: importKey.value.trim(), passphrase: passphrase.value,
    });
    return button;
  });
  if (!how) return;
  await refresh();
  if (how === 'connect') tabs.open(byID(id) ?? await backend.get(id));
  else toast(`${name.value.trim()} saved`);
}
