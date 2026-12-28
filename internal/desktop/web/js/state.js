// What the page knows. Views call changed() after changing it, and draw again
// when told to.

export const state = {
  version: '',
  servers: [],
  vault: { address: '', user: '', signedIn: false, expires: 0 },
  personalLogins: [],
  sharedLogins: [],
};

const watchers = [];
export const onChange = (f) => watchers.push(f);
export const changed = () => watchers.forEach((f) => f());

export const isPersonal = (s) => s.env === 'personal';
export const byID = (id) => state.servers.find((s) => s.id === id);
export const address = (s) => `${s.user}@${s.host}` + (s.port === 22 ? '' : ':' + s.port);

// Production is always red, so it is harder to type in the wrong window.
export function color(env) {
  if (/^(prod|live)/i.test(env)) return 'var(--red)';
  if (env === 'personal') return 'var(--blue)';
  if (/^(stag|uat|pre|test|qa)/i.test(env)) return 'var(--amber)';
  return 'var(--violet)';
}

// What a server is for, guessed from its name, so that a list is quicker to read.
export function picture({ name }) {
  if (/db|sql|postgres|mongo|redis|data/i.test(name)) return 'disk';
  if (/web|www|nginx|http|front/i.test(name)) return 'globe';
  if (/gate|bastion|jump|vpn|proxy/i.test(name)) return 'gate';
  return 'server';
}

export const title = (env) => /^(uat|qa|sit|dr)\d*$/i.test(env) ? env.toUpperCase() : env[0].toUpperCase() + env.slice(1);

export function timeLeft() {
  if (!state.vault.expires) return '';
  const m = Math.max(0, Math.round((state.vault.expires - Date.now()) / 60000));
  return `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, '0')}m`;
}

// Settings of this window. They may be lost, so nothing depends on them.
const defaults = { theme: 'system', fontSize: 14, interface: 1, monitor: true, screenReader: false, folded: [], favourites: [], recent: [] };
export const settings = (() => {
  try {
    return { ...defaults, ...JSON.parse(localStorage.getItem('settings')) };
  } catch {
    return { ...defaults };
  }
})();

export function set(name, value) {
  settings[name] = value;
  try {
    localStorage.setItem('settings', JSON.stringify(settings));
  } catch { /* kept until the window closes */ }
  changed();
}

export const isFavourite = (s) => settings.favourites.includes(s.id);
export const toggleFavourite = (s) =>
  set('favourites', isFavourite(s) ? settings.favourites.filter((id) => id !== s.id) : [...settings.favourites, s.id]);
export const remember = (s) => set('recent', [s.id, ...settings.recent.filter((id) => id !== s.id)].slice(0, 6));
