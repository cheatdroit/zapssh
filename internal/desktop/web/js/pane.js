// A pane is one terminal with a session in it.
import { Terminal as Screen } from '../vendor/xterm.mjs';
import { FitAddon } from '../vendor/addon-fit.mjs';
import { WebLinksAddon } from '../vendor/addon-web-links.mjs';
import { WebglAddon } from '../vendor/addon-webgl.mjs';
import { Terminal, copyText, openLink } from './backend.js';
import { confirm, h, iconButton, message, toast } from './dom.js';
import { color, settings, title } from './state.js';

const dark = {
  background: '#0e1011', foreground: '#eceff1', cursor: '#5b8cff', selectionBackground: '#2f4a85',
  black: '#2e3338', red: '#ff7b7b', green: '#5fd39a', yellow: '#f0b45a', blue: '#6c9bff', magenta: '#d59bee', cyan: '#62cfe0', white: '#d5dade',
  brightBlack: '#7d8790', brightRed: '#ff9d9d', brightGreen: '#86e5b5', brightYellow: '#ffd08a', brightBlue: '#97b9ff', brightMagenta: '#e6bdf7', brightCyan: '#93e3ef', brightWhite: '#ffffff',
};
const light = {
  background: '#ffffff', foreground: '#15181b', cursor: '#1f5eff', selectionBackground: '#bcd0ff',
  black: '#15181b', red: '#c62a2f', green: '#18794e', yellow: '#95580a', blue: '#1f5eff', magenta: '#7d3c98', cyan: '#0b7285', white: '#6b747c',
  brightBlack: '#555d65', brightRed: '#a01c20', brightGreen: '#0f5c39', brightYellow: '#734300', brightBlue: '#1546c4', brightMagenta: '#612c78', brightCyan: '#075766', brightWhite: '#15181b',
};
const prefersDark = matchMedia('(prefers-color-scheme: dark)');
const isDark = () => settings.theme === 'dark' || settings.theme === 'system' && prefersDark.matches;

// Drawing with the graphics card is fastest, and is dependable in the browser
// engine that Windows uses.
const useCard = /Edg|Chrome/.test(navigator.userAgent);

// Answers that the terminal itself gives to programs, which are not typing.
const automatic = /^\x1b(\[[?>=<]?[\d;]*[cRnMmIOty]|[\]P])/;

// How much shown output to report at once.
const reportEvery = 64 * 1024;

export class Pane {
  // on has changed(pane), ended(pane, notes), typed(pane, input),
  // pasted(pane, text), focused(pane) and close(pane).
  constructor(server, on) {
    this.server = server;
    this.on = on;
    this.status = 'connecting';
    this.screenEl = h('div', { class: 'screen' });
    this.el = h('section', { class: 'pane', color: color(server.env), 'aria-label': server.name },
      h('div', { class: 'head' }, h('b', { class: 'clip' }, server.name), h('span', { class: 'clip' }, title(server.env)),
        iconButton('close', 'Close this session', () => on.close(this), { class: 'small' })),
      this.screenEl);

    this.screen = new Screen({
      fontFamily: '"Cascadia Mono", "Cascadia Code", Consolas, "Ubuntu Mono", "DejaVu Sans Mono", monospace',
      cursorBlink: true, scrollback: 10000, ...this.look(),
    });
    this.fit = new FitAddon();
    this.screen.loadAddon(this.fit);
    this.screen.loadAddon(new WebLinksAddon((e, url) => { if (e.ctrlKey) openLink(url); }));
    this.screen.onData((d) => {
      this.type(d);
      if (!this.pasting && !automatic.test(d)) on.typed(this, d);
    });
    this.screen.onBinary((d) => this.terminal?.send(0, Uint8Array.from(d, (c) => c.charCodeAt(0))));
    this.screen.onResize(({ cols, rows }) => this.terminal?.tell({ cols, rows }));

    this.el.addEventListener('focusin', () => on.focused(this));
    this.screenEl.addEventListener('mousedown', () => { if (!this.notice) setTimeout(() => this.focus()); });
    // As in MobaXterm, marking text copies it and the right button pastes.
    this.screenEl.addEventListener('mouseup', (e) => { if (e.button === 0) setTimeout(() => this.copy()); });
    this.el.addEventListener('paste', (e) => {
      if (this.notice?.contains(e.target)) return;
      e.preventDefault();
      e.stopPropagation();
      on.pasted(this, e.clipboardData.getData('text/plain'));
    }, true);
    this.observer = new ResizeObserver(() => this.resize());
    this.observer.observe(this.screenEl);
  }

  look() {
    return { screenReaderMode: settings.screenReader, fontSize: settings.fontSize, theme: isDark() ? dark : light, minimumContrastRatio: isDark() ? 1 : 4.5 };
  }

  restyle() {
    Object.assign(this.screen.options, this.look());
    this.resize();
  }

  // start must be called once the pane is on the page, so its size is known.
  start() {
    this.screen.open(this.screenEl);
    this.visible(true);
    this.connect();
  }

  connect() {
    this.show(null);
    this.setStatus('connecting');
    this.unreported = 0;
    let connected = false;
    this.screen.write(`\x1b[2mConnecting to ${this.server.name}...\x1b[0m\r\n`);
    const terminal = new Terminal(this.server.id, this.screen.cols, this.screen.rows, {
      output: (bytes) => {
        // Text may come before the login, such as a refused password.
        if (connected && this.status === 'connecting') this.setStatus('ready');
        this.screen.write(bytes, () => {
          this.unreported += bytes.length;
          if (this.unreported >= reportEvery) {
            terminal.tell({ read: this.unreported });
            this.unreported = 0;
          }
        });
      },
      message: (m) => {
        if (m.connected) connected = true;
        if (m.ask) this.ask(m.ask);
        if (m.askDone && this.asking) this.show(null);
        if (m.ended) this.ended(m.ended);
      },
      closed: () => {
        if (this.terminal === terminal && this.status !== 'ended') {
          this.ended({ failed: true, error: 'The session was cut off.', notes: null });
        }
      },
    });
    this.terminal = terminal;
  }

  setStatus(status) {
    this.status = status;
    this.on.changed(this);
  }

  ended({ failed, error, notes }) {
    this.setStatus('ended');
    if (!failed) {
      this.on.ended(this, notes ?? []);
      return;
    }
    // Leave the modes a program may have been in when it was cut off.
    const full = this.screen.buffer.active.type === 'alternate' ? '\x1b[?1049l' : '';
    this.screen.write(full + '\x1b[?9l\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1l\x1b[?2004l\x1b[?25h\x1b[0m\r\n');
    this.show(h('form', { class: 'notice low', onsubmit: (e) => { e.preventDefault(); this.connect(); this.focus(); } },
      h('h2', {}, `The connection to ${this.server.name} failed or was lost`),
      error && h('p', {}, message(error)),
      (notes ?? []).map((n) => h('p', { class: 'dim' }, message(n))),
      h('div', { class: 'row end' },
        h('button', { type: 'button', class: 'btn', onclick: () => this.on.close(this) }, 'Close'),
        h('button', { class: 'btn main', autofocus: true }, 'Connect again'))));
  }

  // ask puts ssh's question in front of the terminal.
  ask({ prompt, hide }) {
    const answer = (a) => this.terminal.tell({ answer: a });
    const cancel = () => this.terminal.tell({ cancel: true });
    const box = (...content) => {
      this.show(h('form', {
        class: 'notice',
        onsubmit: (e) => { e.preventDefault(); answer(new FormData(e.target).get('answer') ?? 'yes'); },
        onkeydown: (e) => { if (e.key === 'Escape') { e.stopPropagation(); cancel(); } },
      }, ...content));
      this.asking = true;
    };
    const no = h('button', { type: 'button', class: 'btn', onclick: cancel }, 'Cancel');
    if (!hide && prompt.includes('yes/no')) {
      box(h('h2', {}, 'Is this the right server?'),
        h('p', {}, 'zapssh has not connected to it before. If you can, compare the fingerprint with one from its administrator.'),
        h('p', { class: 'dim' }, prompt.replace(/\s*Are you sure[^]*$/, '')),
        h('div', { class: 'row end' }, no, h('button', { class: 'btn main', autofocus: true }, 'Trust and connect')));
      return;
    }
    const personal = prompt.match(/Password for (.*) \(personal\/.*\): $/);
    const refused = prompt.startsWith('That password was not accepted.');
    box(h('h2', {}, personal ? `Password for ${personal[1]}` : 'The server asks'),
      refused && h('p', { class: 'error' }, 'That password was not accepted. Try again.'),
      !personal && h('p', {}, prompt),
      h('label', { class: 'field' }, h('input', { name: 'answer', type: hide ? 'password' : 'text', autocomplete: 'off', spellcheck: 'false', autofocus: true, 'aria-label': 'Answer' }),
        personal && h('small', {}, 'Saved on this computer once it has worked, so you type it only once.')),
      h('div', { class: 'row end' }, no, h('button', { class: 'btn main' }, 'Continue')));
  }

  show(notice) {
    this.notice?.remove();
    this.notice = notice;
    this.asking = false;
    if (notice) this.el.append(notice);
    if (this.focused) this.focus();
  }

  type(input) { if (this.status !== 'ended') this.terminal?.type(input); }

  paste(text) {
    this.pasting = true;
    this.screen.paste(text);
    this.pasting = false;
  }

  copy() {
    const text = this.screen.getSelection();
    if (text) copyText(text).catch((err) => toast(message(err)));
    return !!text;
  }

  focus() {
    // A question that opens must not take typing from another dialog.
    if (document.querySelector('dialog[open]')) return;
    if (this.notice) (this.notice.querySelector('[autofocus]') ?? this.notice.querySelector('button')).focus();
    else this.screen.focus();
  }

  resize() {
    if (this.screenEl.offsetWidth > 20 && this.screenEl.offsetHeight > 20 && this.screen.element) this.fit.fit();
  }

  // visible is called when the pane's tab is shown or hidden. Browsers allow
  // only a few places that draw with the graphics card at once.
  visible(yes) {
    if (yes && useCard && !this.card) {
      try {
        this.card = new WebglAddon();
        this.card.onContextLoss(() => this.visible(false));
        this.screen.loadAddon(this.card);
      } catch {
        this.card = null; // drawn the ordinary way
      }
    } else if (!yes && this.card) {
      this.card.dispose();
      this.card = null;
    }
    if (yes) this.resize(); // the two ways of drawing differ in line height
  }

  dispose() {
    this.status = 'ended';
    this.observer.disconnect();
    this.terminal?.close();
    this.visible(false);
    this.screen.dispose();
    this.el.remove();
  }
}

// cleanPaste prepares text for pasting into panes, or returns '' if the user
// decides against it.
export async function cleanPaste(text, panes) {
  // An escape code could pretend that the paste has ended, and make the shell
  // run what follows.
  text = text.replace(/[\x1b\x9b]/g, '');
  const lines = text.trimEnd().split(/\r?\n/).length;
  if ((lines > 1 || /[\r\n]/.test(text)) && panes.some((p) => !p.screen.modes.bracketedPasteMode)) {
    const what = lines > 1 ? `these ${lines} lines` : 'this line';
    if (!await confirm(`Paste ${what}?`, `The server may run ${lines > 1 ? 'each line' : 'it'} at once: ${text.trim().slice(0, 300)}`, 'Paste', false)) return '';
  }
  return text;
}
