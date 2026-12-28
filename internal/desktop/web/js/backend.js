// Everything the page asks from the program behind it.
import { Browser, Call, Clipboard, Events, Stream } from '/wails/runtime.js';

const call = (method) => (...args) =>
  Call.ByName('github.com/cheatdroit/zapssh/internal/desktop.Backend.' + method, ...args);

export const backend = {
  state: call('State'),
  refresh: call('Refresh'),
  get: call('Get'),
  save: call('Save'),
  remove: call('Remove'),
  forget: call('Forget'),
  signIn: call('SignIn'),
  signOut: call('SignOut'),
  chooseKeyFile: call('ChooseKeyFile'),
};

export const copyText = (text) => Clipboard.SetText(text);
export const pasteText = () => Clipboard.Text();

export function openLink(url) {
  if (/^https?:\/\//i.test(url)) Browser.OpenURL(url);
}

// onCloseAsked is called when the window is closed while sessions are open.
export const onCloseAsked = (f) => Events.On('close-asked', f);
export const closeWindow = () => Events.Emit('close-now');

// Monitor watches how busy a server is.
export class Monitor {
  constructor(server, show, ended) {
    this.stream = new Stream('monitor');
    this.stream.binaryType = 'arraybuffer';
    this.stream.onopen = () => this.stream.send(encoder.encode(server));
    this.stream.onmessage = (e) => show(JSON.parse(decoder.decode(e.data)));
    this.stream.onclose = ended;
  }

  close() { this.stream.close(); }
}

const text = 0, message = 1; // see session.go
const encoder = new TextEncoder(), decoder = new TextDecoder();

// Terminal is the connection of one pane.
export class Terminal {
  // on has output(bytes), message(object) and closed().
  constructor(server, cols, rows, on) {
    this.stream = new Stream('terminal');
    this.stream.binaryType = 'arraybuffer';
    this.stream.onopen = () => this.tell({ open: server, cols, rows });
    this.stream.onmessage = (e) => {
      const frame = new Uint8Array(e.data);
      if (frame[0] === text) on.output(frame.subarray(1));
      else on.message(JSON.parse(decoder.decode(frame.subarray(1))));
    };
    this.stream.onclose = () => on.closed();
  }

  send(kind, bytes) {
    if (this.stream.readyState !== 1) return;
    const frame = new Uint8Array(bytes.length + 1);
    frame[0] = kind;
    frame.set(bytes, 1);
    this.stream.send(frame);
  }

  type(input) { this.send(text, encoder.encode(input)); }
  tell(m) { this.send(message, encoder.encode(JSON.stringify(m))); }
  close() { this.stream.close(); }
}
