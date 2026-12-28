// Signing in to Vault or OpenBao.
import { backend } from './backend.js';
import { cancelButton, dialog, h, toast } from './dom.js';
import { changed, state, timeLeft } from './state.js';
import { refresh } from './servers.js';

const input = (props) => h('input', { autocomplete: 'off', autocapitalize: 'off', spellcheck: 'false', ...props });

// signIn resolves to whether the user signed in.
export async function signIn(why) {
  const address = input({ id: 'vault-address', value: state.vault.address, placeholder: 'https://vault.example.com:8200' });
  const user = input({ id: 'vault-user', value: state.vault.user });
  const password = input({ id: 'vault-password', type: 'password' });
  (!address.value ? address : !user.value ? user : password).setAttribute('autofocus', '');
  const done = await dialog('Sign in to Vault or OpenBao', (close) => [
    why && h('p', { class: 'dim' }, why),
    h('label', { class: 'field' }, 'Address', address),
    h('div', { class: 'pair' }, h('label', { class: 'field' }, 'Username', user), h('label', { class: 'field' }, 'Password', password)),
    h('div', { class: 'row end' }, cancelButton(close), h('button', { class: 'btn main' }, 'Sign in')),
  ].filter(Boolean), async () => {
    state.vault = await backend.signIn(address.value.trim(), user.value.trim(), password.value);
  });
  if (!done) return false;
  changed();
  toast(timeLeft() ? `Signed in for ${timeLeft()}` : 'Signed in');
  refresh();
  return true;
}

export function account() {
  const v = state.vault;
  const day = 8 * 3600000; // how long zapssh asks for
  return dialog('Vault', (close) => [
    h('p', { class: 'dim' }, `Signed in as ${v.user} at ${v.address}. Certificates and passwords for shared servers come from there when you connect, and are not stored on this computer.`),
    ...(v.expires ? [
      h('div', { class: 'big' }, timeLeft()),
      h('div', { class: 'bar' }, h('i', { style: `width: ${Math.min(100, Math.max(0, (v.expires - Date.now()) / day * 100))}%` })),
      h('p', { class: 'dim' }, 'left of your sign-in. Open sessions stay open when it ends.'),
    ] : []),
    h('div', { class: 'row end' }, h('button', { class: 'btn' }, 'Sign out'), h('button', { type: 'button', class: 'btn main', onclick: close, autofocus: true }, 'Done')),
  ], async () => {
    state.vault = await backend.signOut();
    Object.assign(state, await backend.state());
    changed();
    toast('Signed out');
  });
}
