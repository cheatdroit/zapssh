// What the window shows while no session is in front.
import { h, icon, iconButton, keepFocus } from './dom.js';
import { address, byID, color, isFavourite, picture, settings, state, title, toggleFavourite } from './state.js';

const some = 12; // other servers to show; the list on the left has them all

export function draw(el, { open, edit, more, signIn }) {
  const card = (s, place) => h('div', {
    class: 'card', color: color(s.env),
    oncontextmenu: (e) => { e.preventDefault(); more(s, e.clientX, e.clientY); },
  },
    h('button', { 'data-key': place + s.id, title: `Connect to ${s.name}`, onclick: () => open(s) },
      h('span', { class: 'pic' }, icon(picture(s))),
      h('span', {}, h('b', { class: 'clip' }, s.name), h('small', { class: 'clip' }, address(s)), h('em', {}, title(s.env)))),
    iconButton('star', isFavourite(s) ? `Remove ${s.name} from favourites` : `Add ${s.name} to favourites`, () => toggleFavourite(s),
      { class: 'small' + (isFavourite(s) ? ' liked' : ''), 'data-key': '*' + place + s.id, 'aria-pressed': String(isFavourite(s)) }));
  const cards = (label, servers) => servers.length > 0 && h('section', {}, h('h2', {}, label), h('div', { class: 'cards' }, servers.map((s) => card(s, label))));
  const choice = (pic, name, text, onclick, main) => h('button', { class: 'choice' + (main ? ' main' : ''), onclick }, icon(pic), h('b', {}, name), h('span', {}, text));

  keepFocus(el, () => {
    if (!state.servers.length) {
      el.replaceChildren(h('div', { class: 'first' },
        h('h1', {}, 'Add your first server'),
        h('p', {}, 'You need its address and a username. A password is asked once and then saved.'),
        h('div', { class: 'pair' },
          choice('plus', 'Add a server', 'Kept on this computer. Log in with a password or an SSH key.', () => edit(), true),
          !state.vault.signedIn && choice('lock', 'Sign in to Vault or OpenBao', "See your team's servers, without passwords to type.", () => signIn()))));
      return;
    }
    const known = (ids) => ids.map(byID).filter(Boolean);
    const liked = known(settings.favourites), recent = known(settings.recent).filter((s) => !isFavourite(s));
    const others = state.servers.filter((s) => !liked.includes(s) && !recent.includes(s)).slice(0, some);
    el.replaceChildren(h('div', { class: 'start' },
      h('h1', {}, 'Connect to a server'),
      h('p', {}, 'Pick one here or on the left, or press ', h('kbd', {}, 'Ctrl+Shift+K'), ' and type its name.'),
      cards('Favourites', liked) || [], cards('Recent', recent) || [],
      cards(liked.length + recent.length ? 'Other servers' : 'Your servers', others) || []));
  });
}
