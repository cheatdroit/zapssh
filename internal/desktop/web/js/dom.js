// Small helpers for building the page. Text is always added as text, never as
// HTML, because server names and messages come from elsewhere.

export const $ = (selector) => document.querySelector(selector);

// h makes an element: h('button', {class: 'btn', onclick: f}, 'Save').
export function h(tag, props = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'color') el.style.setProperty('--c', v);
    else if (k === 'value') el.value = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  el.append(...children.flat(Infinity).filter((c) => c !== undefined && c !== null && c !== false));
  return el;
}

const paths = {
  bolt: 'M13 2 4 14h6l-1 8 9-12h-6z',
  server: 'M4 4h16v7H4zM4 13h16v7H4zM8 7.5h.01M8 16.5h.01',
  lock: 'M5 11h14v9H5zM8 11V8a4 4 0 0 1 8 0v3',
  gear: 'M4 7h9M17 7h3M4 17h3M11 17h9M15 5a2 2 0 1 0 0 4 2 2 0 0 0 0-4M9 15a2 2 0 1 0 0 4 2 2 0 0 0 0-4',
  plus: 'M12 5v14M5 12h14',
  close: 'M6 6l12 12M18 6 6 18',
  search: 'M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14M16 16l5 5',
  down: 'M6 9l6 6 6-6',
  more: 'M5 12h.01M12 12h.01M19 12h.01',
  columns: 'M3 4h18v16H3zM12 4v16',
  rows: 'M3 4h18v16H3zM3 12h18',
  everywhere: 'M4 5h16v11H4zM9 20h6M8 9l2 2-2 2M12 13h4',
  edit: 'M4 20h4L19 9l-4-4L4 16z',
  copy: 'M8 8h12v12H8zM16 8V4H4v12h4',
  trash: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13',
  key: 'M8 11a4 4 0 1 0 0 8 4 4 0 0 0 0-8M11 12l9-9M16 7l3 3',
  certificate: 'M12 3l7 3v5c0 5-3 8-7 10-4-2-7-5-7-10V6zM9 12l2 2 4-4',
  password: 'M3 8h18v8H3zM7 12h.01M12 12h.01M17 12h.01',
  play: 'M7 5l12 7-12 7z',
  refresh: 'M20 11a8 8 0 1 0-2 6M20 5v6h-6',
  chip: 'M7 7h10v10H7zM10 3v4M14 3v4M10 17v4M14 17v4M3 10h4M3 14h4M17 10h4M17 14h4',
  memory: 'M3 7h18v9H3zM7 16v3M12 16v3M17 16v3M8 10v3M12 10v3M16 10v3',
  up: 'M12 20V8M6 13l6-6 6 6M5 4h14',
  download: 'M12 4v12M6 11l6 6 6-6M5 20h14',
  clock: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M12 7v5l3 3',
  user: 'M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8M4 21c0-4 3.5-6 8-6s8 2 8 6',
  disk: 'M4 6c0-4 16-4 16 0v12c0 4-16 4-16 0zM4 6c0 4 16 4 16 0M4 12c0 4 16 4 16 0',
  star: 'M12 3l2.7 5.6 6.1.8-4.5 4.3 1.1 6.1L12 16.9 6.6 19.8l1.1-6.1L3.2 9.4l6.1-.8z',
  home: 'M4 11l8-7 8 7M6 9.5V20h12V9.5M10 20v-6h4v6',
  globe: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M3 12h18M12 3c5 5 5 13 0 18M12 3c-5 5-5 13 0 18',
  gate: 'M12 3l7 3v5c0 5-3 8-7 10-4-2-7-5-7-10V6zM8.5 12h7M13 9.5l2.5 2.5-2.5 2.5',
  sidebar: 'M3 4h18v16H3zM9 4v16',
};

// keepFocus draws again without losing the keyboard's place. Buttons that may
// have it are told apart by data-key.
export function keepFocus(el, draw) {
  const active = document.activeElement;
  const key = el.contains(active) ? active.dataset.key : undefined;
  draw();
  if (key) [...el.querySelectorAll('[data-key]')].find((x) => x.dataset.key === key)?.focus({ preventScroll: true });
}

// arrows moves between the buttons that match selector with two arrow keys.
export const arrows = (selector, back, on) => (e) => {
  if (e.key !== back && e.key !== on) return;
  const all = [...e.currentTarget.querySelectorAll(selector)], i = all.indexOf(e.target);
  if (i < 0) return;
  e.preventDefault();
  all[i + (e.key === on ? 1 : -1)]?.focus();
};

export function icon(name) {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  const path = document.createElementNS(ns, 'path');
  path.setAttribute('d', paths[name]);
  svg.append(path);
  return svg;
}

export const iconButton = (name, label, onclick, props = {}) =>
  h('button', { type: 'button', title: label, 'aria-label': label, onclick, ...props, class: 'icon ' + (props.class ?? '') }, icon(name));

let toastTimer;
export function toast(text) {
  const el = $('#toast');
  // An open dialog covers everything outside it.
  (document.querySelector('dialog[open]') ?? document.body).append(el);
  el.textContent = text;
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    el.hidden = true;
    document.body.append(el);
  }, 4000);
}

// dialog shows a form in front of everything. submit gets the pressed button
// and may throw: its message is shown and the dialog stays open. The result is
// what submit returned, or undefined if the dialog was dismissed.
export function dialog(title, content, submit) {
  return new Promise((resolve) => {
    let result;
    const error = h('p', { class: 'error', role: 'alert', hidden: true });
    const form = h('form', {
      onsubmit: async (e) => {
        e.preventDefault();
        const buttons = [...form.querySelectorAll('button')].filter((b) => !b.disabled);
        error.hidden = true;
        buttons.forEach((b) => (b.disabled = true));
        try {
          result = (await submit?.(e.submitter?.value)) ?? true;
          el.close();
        } catch (err) {
          error.textContent = message(err);
          error.hidden = false;
          error.scrollIntoView({ block: 'nearest' });
        } finally {
          buttons.forEach((b) => (b.disabled = false));
        }
      },
    });
    const el = h('dialog', {
      onclose: () => {
        const t = $('#toast');
        if (el.contains(t)) document.body.append(t);
        el.remove();
        resolve(result);
      },
    }, h('div', { class: 'title' }, h('h1', {}, title), iconButton('close', 'Close', () => el.close())), form);
    const body = typeof content === 'function' ? content(() => el.close()) : content;
    form.append(...body.slice(0, -1), error, body.at(-1));
    document.body.append(el);
    el.showModal();
    (form.querySelector('[autofocus]') ?? form.querySelector('input:enabled, button'))?.focus();
  });
}

export const cancelButton = (close, label = 'Cancel') => h('button', { type: 'button', class: 'btn', onclick: close }, label);

export const confirm = (title, text, yes, danger = true, no = 'Cancel') =>
  dialog(title, (close) => [
    h('p', { class: 'dim' }, text),
    h('div', { class: 'row end' }, cancelButton(close, no), h('button', { class: 'btn ' + (danger ? 'danger' : 'main'), autofocus: true }, yes)),
  ]);

export function message(err) {
  const text = String(err?.message ?? err);
  return text ? text[0].toUpperCase() + text.slice(1) : 'Something went wrong';
}

// menu shows a context menu. Items are [icon, label, action, danger] or null
// for a line.
export function menu(x, y, items) {
  document.querySelector('.menu')?.remove();
  const before = document.activeElement;
  const buttons = [];
  const close = () => {
    el.remove();
    removeEventListener('pointerdown', outside, true);
  };
  const outside = (e) => el.contains(e.target) || close();
  const el = h('div', {
    class: 'menu', role: 'menu',
    onkeydown: (e) => {
      const i = buttons.indexOf(document.activeElement);
      if (e.key === 'ArrowDown') buttons[(i + 1) % buttons.length].focus();
      else if (e.key === 'ArrowUp') buttons[(i - 1 + buttons.length) % buttons.length].focus();
      else if (e.key === 'Escape' || e.key === 'Tab') { close(); before?.focus(); }
      else return;
      e.preventDefault();
    },
  }, items.map((item) => {
    if (!item) return h('hr');
    const [name, label, action, danger] = item;
    const b = h('button', { role: 'menuitem', class: danger && 'danger', onclick: () => { close(); action(); } }, icon(name), label);
    buttons.push(b);
    return b;
  }));
  document.body.append(el);
  const r = el.getBoundingClientRect(), zoom = r.width / el.offsetWidth > 1.02 ? r.width / el.offsetWidth : Number(getComputedStyle(el).zoom) || 1;
  el.style.left = Math.max(8, Math.min(x, innerWidth - r.width - 8)) / zoom + 'px';
  el.style.top = Math.max(8, Math.min(y, innerHeight - r.height - 8)) / zoom + 'px';
  buttons[0].focus();
  addEventListener('pointerdown', outside, true);
}
