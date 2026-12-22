// weif admin: state, server calls and user actions. views.js draws the page.

import { patch } from './dom.js';
import { needsReply } from './parts.js';
import { nameOf } from './people.js';
import { hostOptions, openEvent, requestKey, visibleEvents } from './plans.js';
import { NOTE_MAX_LENGTH, page, SYNC_FAILED } from './views.js';

const POLL_MS = 15000;
const REQUEST_TIMEOUT_MS = 20000;
const TOAST_MS = 2600;

const root = document.getElementById('app');

const state = {
  view: 'plans',
  user: null,

  // Server data; null until it first loads.
  events: null,
  eventsFailed: false,
  personas: null,
  personasFailed: false,
  cities: [],
  baseEmail: '',
  nextAliasEmail: '',
  lastSync: null,
  syncFailed: false,

  // Plans
  personFilter: 'all',
  listOpen: true, // narrow windows show either the list or the open plan
  eventId: null,
  openEvent: null, // the open plan's list entry, kept if it leaves the list
  workspace: null,
  workspaceFailed: false,
  workspaceGone: false,
  tab: null,
  threadId: null,
  deciding: new Set(), // requests being answered, as requestKey()
  drafts: new Map(), // unsent text per chat
  sending: new Set(), // chats with a message on its way
  opened: false, // whether the operator chose the open plan, not the page
  readEventId: null, // the open plan, once its messages were marked read

  peopleFilter: 'all',
  signIn: { step: 'email', email: '', error: '', busy: false },
  dialog: null,
  toast: null,
  brokenImages: new Set(),
};

// ---------- Rendering ----------

const nearBottom = (el) => el.scrollHeight - el.scrollTop - el.clientHeight < 80;

function render() {
  if (leaving) return; // keep the page as it was until the next one opens
  const before = root.querySelector('.wa-messages');
  // A hidden log has no height, so it goes to the newest message once shown.
  const follow = before && (before.clientHeight === 0 || nearBottom(before));
  patch(root, [page(state)]);
  const messages = root.querySelector('.wa-messages');
  if (messages && (messages !== before || follow)) messages.scrollTop = messages.scrollHeight;

  const titles = { plans: 'Plans', people: 'People', signin: 'Sign in' };
  document.title = `${titles[state.view]} · weif admin`;
  markRead();
}

/** When an action hid the focused element, focuses the first of these to exist. */
function focusIfLost(...selectors) {
  const active = document.activeElement;
  const lost = !active || active === document.body || active.getClientRects().length === 0;
  if (!lost) return;
  const targets = selectors.map((selector) => root.querySelector(selector));
  targets.find(Boolean)?.focus();
}

let toastTimer;
let toastId = 0;
function toast(text, ok = true) {
  toastId += 1;
  state.toast = { id: toastId, text, ok };
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    state.toast = null;
    render();
  }, TOAST_MS);
  render();
}

// ---------- Server ----------

class ApiError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status; // 0 when no answer arrived
  }
}

/** Leaves through a page load, which also drops everything held in memory. */
function goToSignIn() {
  if (leaving) return; // asking again would restart the page load
  clearTimeout(pollTimer);
  leaving = true;
  window.location.replace('/sign-in');
}

let leaving = false;

async function api(path, { body, method = body ? 'POST' : 'GET', signedOut401 = true } = {}) {
  let response;
  let data = null;
  try {
    response = await fetch(path, {
      method,
      credentials: 'same-origin',
      headers: body ? { 'Content-Type': 'application/json' } : {},
      body: body && JSON.stringify(body),
      signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
    });
    if (response.status !== 204) {
      const text = await response.text();
      data =
        text && response.headers.get('Content-Type')?.includes('json') ? JSON.parse(text) : null;
    }
  } catch {
    throw new ApiError(0, '');
  }
  if (response.status === 401 && signedOut401) {
    goToSignIn();
    throw new ApiError(401, '');
  }
  if (!response.ok) throw new ApiError(response.status, data?.error || '');
  if (response.status !== 204 && !data) throw new ApiError(0, '');
  return data;
}

/** Shares one request between callers, so polls and clicks never double up. */
const inFlight = new Map();
function getOnce(path) {
  if (!inFlight.has(path)) {
    const request = api(path).finally(() => {
      if (inFlight.get(path) === request) inFlight.delete(path);
    });
    inFlight.set(path, request);
  }
  return inFlight.get(path);
}

// The loaders update the state and return whether the server answered.

async function loadUser() {
  if (state.user) return true;
  try {
    state.user = (await getOnce('/api/session')).user;
    return true;
  } catch {
    return false;
  }
}

const PERSONAS_PATH = '/api/admin/personas';
const EVENTS_PATH = `${PERSONAS_PATH}/events`;
const workspacePath = (id) => `${EVENTS_PATH}/${id}/workspace`;

/** Answers to requests sent before the operator's last change don't show it yet. */
let changesVersion = 0;

async function loadEvents() {
  const version = changesVersion;
  try {
    const { events } = await getOnce(EVENTS_PATH);
    if (version !== changesVersion) return loadEvents();
    state.events = events;
    state.eventsFailed = false;
    state.lastSync = Date.now();
    state.openEvent = events.find(({ id }) => id === state.eventId) || state.openEvent;
    dropMissingFilters();
    if (state.eventId === null) {
      // After a reload, the plan that was open comes back.
      const event = planInHistory();
      if (event) showPlan(event);
      else openFirst();
    }
    return true;
  } catch {
    state.eventsFailed = true;
    return false;
  }
}

let personasVersion = 0;

/** Discards answers to requests sent before now, which may miss a new person. */
function expirePersonas() {
  personasVersion += 1;
  inFlight.delete(PERSONAS_PATH);
}

async function loadPersonas() {
  const version = personasVersion;
  try {
    const data = await getOnce(PERSONAS_PATH);
    if (version !== personasVersion) return loadPersonas();
    state.personas = data.personas;
    state.cities = data.cities;
    state.baseEmail = data.base_email;
    state.nextAliasEmail = data.next_alias_email;
    state.personasFailed = false;
    dropMissingFilters();
    return true;
  } catch {
    state.personasFailed = true;
    return false;
  }
}

async function loadWorkspace() {
  const id = state.eventId;
  if (id === null || state.workspaceGone) return true;
  const version = changesVersion;
  try {
    const workspace = await getOnce(workspacePath(id));
    if (id !== state.eventId) return true;
    if (version !== changesVersion) return loadWorkspace();
    state.workspace = workspace;
    state.workspaceFailed = false;
    // Picked once, so a later poll can't switch what is being read.
    if (!state.tab) state.tab = workspace.requests.length ? 'requests' : 'chat';
    const { conversations } = workspace;
    if (!conversations.some((conversation) => conversation.id === state.threadId)) {
      const first = conversations.find(({ unread }) => unread > 0) || conversations[0];
      state.threadId = first ? first.id : null;
    }
    return true;
  } catch (error) {
    if (id !== state.eventId) return true;
    if (error.status === 404) {
      state.workspaceGone = true;
      state.workspace = null;
      return true;
    }
    state.workspaceFailed = true;
    return false;
  }
}

/** The last read sent per chat, so redraws don't repeat it; a later poll may. */
const sentReads = new Map();

/** Marks the open chat read once its newest message is on screen. Runs after every redraw. */
async function markRead() {
  const { workspace, eventId } = state;
  if (!state.opened || !workspace || document.visibilityState !== 'visible') return;
  const messages = root.querySelector('.wa-messages');
  // Scrolled up, or hidden behind the list, the newest message isn't on screen.
  if (!messages?.clientHeight || !nearBottom(messages)) return;
  const thread = workspace.conversations.find(({ id }) => id === state.threadId);
  if (!thread?.unread || !thread.messages.length) return;
  const newest = Math.max(...thread.messages.map(({ id }) => id));
  const sent = sentReads.get(thread.id);
  if (sent?.newest >= newest && Date.now() - sent.at < POLL_MS) return;
  sentReads.set(thread.id, { newest, at: Date.now() });
  state.readEventId = eventId;
  try {
    await api(`${PERSONAS_PATH}/conversations/${thread.id}/read`, {
      body: { message_id: newest },
    });
  } catch {
    return; // a later poll tries again
  }
  await reloadPlan(eventId);
}

/** Reloads after a change, discarding answers that were already on their way. */
function reloadPlan(eventId) {
  changesVersion += 1;
  inFlight.delete(EVENTS_PATH);
  inFlight.delete(workspacePath(eventId));
  return show(loadEvents(), loadWorkspace());
}

/** Loads and redraws; for anything outside the poll. */
async function show(...loads) {
  render();
  await Promise.all(loads.map((load) => load.then(render)));
}

// ---------- Polling ----------

let pollTimer;
let polling = false;

async function poll() {
  clearTimeout(pollTimer);
  if (polling || leaving || document.visibilityState !== 'visible') return;
  polling = true;
  let failed = true;
  try {
    const loads = [loadUser(), loadEvents()];
    if (state.view === 'people' || !state.personas) loads.push(loadPersonas());
    if (state.view === 'plans') loads.push(loadWorkspace());
    const answered = await Promise.all(loads.map((load) => load.finally(tryRender)));
    failed = answered.includes(false);
  } catch (error) {
    window.reportError(error);
  } finally {
    polling = false;
    if (!leaving) {
      // Scheduled before anything else can throw, so polling always goes on.
      clearTimeout(pollTimer);
      pollTimer = setTimeout(poll, POLL_MS);
      showSync(failed);
    }
  }
}

/** Redraws and returns whether that worked; the error still reaches the console. */
function tryRender() {
  try {
    render();
    return true;
  } catch (error) {
    window.reportError(error);
    return false;
  }
}

function showSync(failed) {
  // Pictures that failed during an outage get another try once it ends.
  if (state.syncFailed && !failed) state.brokenImages.clear();
  state.syncFailed = failed;
  if (tryRender()) return;
  // The page can't be redrawn, but it must not go on claiming to be up to date.
  state.syncFailed = true;
  for (const el of root.querySelectorAll('.wa-sync, .wa-offline, .wa-announce')) {
    if (el.textContent !== SYNC_FAILED) el.textContent = SYNC_FAILED;
    el.classList.add('failed');
  }
}

// ---------- Plans ----------

function selectEvent(event) {
  if (event && event.id === state.eventId && !state.workspaceGone) return;
  state.eventId = event ? event.id : null;
  state.openEvent = event || null;
  state.workspace = null;
  state.workspaceFailed = false;
  state.workspaceGone = false;
  state.tab = null;
  state.threadId = null;
  state.opened = false;
  state.readEventId = null;
  if (event) show(loadWorkspace());
}

function openFirst() {
  const shown = visibleEvents(state);
  selectEvent(shown.find(needsReply) || shown[0]);
}

// On a phone an open plan covers the list, so it gets its own history entry,
// { plan: id }, and the browser's Back returns to the list.

const planInHistory = () => state.events?.find(({ id }) => id === window.history.state?.plan);

function showPlan(event) {
  state.listOpen = false;
  selectEvent(event);
  state.opened = true;
}

function showList() {
  state.listOpen = true;
  state.opened = false;
}

const focusList = () => focusIfLost('.wa-plan-row[aria-current]', '.wa-select');

/** Keeps the open plan unless the filters now hide it. */
function applyFilters() {
  if (!visibleEvents(state).some(({ id }) => id === state.eventId)) openFirst();
}

function dropMissingFilters() {
  if (!state.personas || !state.events) return;
  if (!hostOptions(state).some(([id]) => id === state.personFilter)) state.personFilter = 'all';
}

// ---------- Views and dialogs ----------

const viewFor = (path) => (path === '/people' ? 'people' : 'plans');

function setView(view, { push = true } = {}) {
  state.view = view;
  const path = view === 'people' ? '/people' : '/';
  if (push && window.location.pathname !== path) window.history.pushState(null, '', path);
  show(view === 'people' ? loadPersonas() : loadWorkspace());
}

let dialogOpener = null;

function openDialog(dialog) {
  if (!state.dialog) dialogOpener = document.activeElement;
  state.dialog = dialog;
  render();
  root.querySelector('#dialog-title').focus();
}

function closeDialog() {
  if (!state.dialog || state.dialog.busy) return;
  state.dialog = null;
  render();
  if (dialogOpener?.isConnected) dialogOpener.focus();
  focusIfLost('.wa-nav a[aria-current]');
  dialogOpener = null;
}

async function copy(text, done) {
  try {
    await navigator.clipboard.writeText(text);
    toast(done);
  } catch {
    toast('Couldn’t copy. Select the text and copy it yourself.', false);
  }
}

const personaById = (id) =>
  state.personas?.find((persona) => persona.id === Number(id)) || state.dialog?.persona;

// ---------- Join requests ----------

const DECISIONS = {
  approve: { done: 'Accepted', verb: 'accept' },
  deny: { done: 'Declined', verb: 'decline' },
};

async function decide(userId, decision) {
  const { eventId, workspace } = state;
  const request = workspace?.requests.find(({ user }) => user.id === userId);
  const key = requestKey(eventId, userId);
  if (!request || state.deciding.has(key)) return;
  const name = nameOf(state, request.user);
  const { done, verb } = DECISIONS[decision];
  state.opened = true;
  state.deciding.add(key);
  render();
  try {
    await api(`${EVENTS_PATH}/${eventId}/requests/${userId}/${decision}`, { method: 'POST' });
    toast(`${done} ${name}`);
  } catch (error) {
    if (error.status === 401) return;
    if (error.status === 409) toast(`${name}’s request was already handled`, false);
    else if (error.status === 410) toast('This plan has ended', false);
    else if (error.status === 404) toast('This plan isn’t available', false);
    else toast(`Couldn’t ${verb} ${name}. Try again.`, false);
  }
  // Also after a failure: the answer may have been lost, not the decision.
  await reloadPlan(eventId);
  state.deciding.delete(key);
  render();
  // Not the next person's button: a second Enter would answer them too.
  if (state.eventId === eventId) focusIfLost('[role="tab"][aria-selected="true"]');
}

// ---------- Messages ----------

const MESSAGE_MAX_LENGTH = 2000;

const messageBox = (threadId) => root.querySelector(`textarea[data-thread="${threadId}"]`);

const threadById = (id) => state.workspace?.conversations.find((thread) => thread.id === id);

async function sendMessage(threadId) {
  const body = (state.drafts.get(threadId) || '').trim();
  if (!body || state.sending.has(threadId)) return;
  if ([...body].length > MESSAGE_MAX_LENGTH) {
    toast(`Keep the message to ${MESSAGE_MAX_LENGTH} characters or fewer`, false);
    return;
  }
  const { eventId } = state;
  const known = new Set(threadById(threadId)?.messages.map(({ id }) => id));
  state.opened = true;
  state.sending.add(threadId);
  render();
  let failure = null;
  try {
    await api(`${PERSONAS_PATH}/conversations/${threadId}/messages`, { body: { body } });
  } catch (error) {
    if (error.status === 401) return;
    failure = error;
  }
  await reloadPlan(eventId);
  // The answer may have been lost, not the message: sending again would repeat it.
  const arrived =
    failure?.status === 0 &&
    threadById(threadId)?.messages.some(
      (msg) => !known.has(msg.id) && msg.body === body && msg.sender_id === state.workspace.host.id,
    );
  state.sending.delete(threadId);
  if (!failure || arrived) {
    state.drafts.delete(threadId);
    const box = messageBox(threadId);
    if (box) box.value = '';
    render();
    const messages = root.querySelector('.wa-messages');
    if (box && messages) messages.scrollTop = messages.scrollHeight;
    return;
  }
  if (failure.status === 410) toast('This plan has ended', false);
  else if (failure.status === 403 || failure.status === 404) toast('This chat is closed', false);
  else toast(failure.status === 400 ? failure.message : 'Couldn’t send. Try again.', false);
}

// ---------- Clicks ----------

const actions = {
  view: (el) => setView(el.dataset.v),
  retry: () => {
    poll();
  },
  signout: async () => {
    try {
      await api('/api/session/logout', { method: 'POST' });
      goToSignIn();
    } catch (error) {
      if (error.status !== 401) toast('Couldn’t sign out. Try again.', false);
    }
  },

  open: (el) => {
    const id = Number(el.dataset.id);
    showPlan(state.events.find((event) => event.id === id));
    render();
    if (window.history.state?.plan) window.history.replaceState({ plan: id }, '');
    else if (!el.getClientRects().length) window.history.pushState({ plan: id }, '');
    focusIfLost('.wa-main h1');
  },
  showList: () => {
    if (window.history.state?.plan) {
      window.history.back(); // popstate shows the list
      return;
    }
    showList();
    render();
    focusList();
  },
  tab: (el) => {
    state.tab = el.dataset.v;
    state.opened = true;
    render();
  },
  thread: (el) => {
    state.threadId = Number(el.dataset.id);
    state.opened = true;
    render();
  },
  // The second click of a double-click may land on the next person.
  accept: (el, { detail }) => detail < 2 && decide(Number(el.dataset.id), 'approve'),
  decline: (el, { detail }) => detail < 2 && decide(Number(el.dataset.id), 'deny'),
  copyLink: () => {
    const url = openEvent(state).share_url;
    closeDialog();
    copy(url, 'Link copied');
  },
  peopleFilter: (el) => {
    state.peopleFilter = el.dataset.v;
    render();
  },
  person: (el) => {
    const persona = personaById(el.dataset.id);
    if (!persona.ready) {
      openDialog({ type: 'setup', persona });
      return;
    }
    state.personFilter = String(persona.id);
    showList();
    applyFilters();
    setView('plans');
    focusIfLost('.wa-plan-row', '.wa-select');
  },
  copyEmail: (el) => copy(personaById(el.dataset.id).email, 'Email copied'),
  addPerson: () => openDialog({ type: 'add', city: '' }),
  newCity: (el) => {
    state.dialog.city = el.dataset.v;
    el.closest('form').elements.city.value = el.dataset.v;
    render();
  },

  close: closeDialog,
  backdrop: (el, event) => {
    // Selecting text can start in the dialog and end outside it.
    if (event.target === el && pressedOn === el) closeDialog();
  },
  // After a reload the code still works, but a new one can't be sent for a minute.
  haveCode: () => {
    const { form } = root.querySelector('[name="email"]');
    if (!form.reportValidity()) return;
    const email = form.elements.email.value.trim();
    state.signIn = { ...state.signIn, step: 'code', sent: false, email, error: '' };
    renderSignIn();
  },
  signInBack: () => {
    state.signIn = { ...state.signIn, step: 'email', error: '' };
    renderSignIn();
  },
};

// Scrolling down to the newest message reads it. Scroll events don't bubble.
root.addEventListener('scroll', markRead, { capture: true, passive: true });

let pressedOn = null;
root.addEventListener('pointerdown', (event) => {
  pressedOn = event.target;
});

root.addEventListener('click', (event) => {
  const el = event.target.closest('[data-act]');
  if (!el) return;
  const newTab = event.metaKey || event.ctrlKey || event.shiftKey;
  if (el.nodeName === 'A' && newTab) return;
  if (el.nodeName === 'A') event.preventDefault();
  actions[el.dataset.act](el, event);
});

root.addEventListener('change', (event) => {
  const name = event.target.dataset.change;
  if (!name) return;
  state[name] = event.target.value;
  applyFilters();
  render();
});

// Image errors don't bubble. Broken pictures fall back to initials or a plain block.
root.addEventListener(
  'error',
  (event) => {
    if (event.target.nodeName !== 'IMG') return;
    state.brokenImages.add(event.target.getAttribute('src'));
    render();
  },
  true,
);

document.addEventListener('keydown', (event) => {
  if (event.key === 'Escape') closeDialog();
  // Enter also confirms a word in Japanese, Chinese and other input methods.
  if (event.key === 'Enter' && event.target.dataset?.thread && !event.shiftKey) {
    if (event.isComposing || event.keyCode === 229) return;
    event.preventDefault();
    if (!event.repeat) event.target.form.requestSubmit();
  }
  const step = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
  if (!step) return;
  if (event.target.matches('[role="tab"]')) {
    const tabs = [...root.querySelectorAll('[role="tab"]')].filter((tab) => tab.offsetParent);
    const next = tabs[(tabs.indexOf(event.target) + step + tabs.length) % tabs.length];
    next.click();
    next.focus();
  } else if (event.target.dataset.digit) {
    digitInput(Number(event.target.dataset.digit) + step)?.focus();
  }
});

// ---------- Forms ----------

const forms = {
  send: (form) => sendMessage(Number(form.elements.message.dataset.thread)),
  signInEmail: async (form) => {
    const email = form.elements.email.value.trim();
    await submitSignIn({ email }, async () => {
      await api('/api/session/start', { body: { email }, signedOut401: false });
      Object.assign(state.signIn, { step: 'code', sent: true });
    });
    if (state.signIn.step === 'code') focusSignIn();
  },
  signInCode: async () => {
    if (state.signIn.busy) return;
    const code = digitInputs()
      .map((input) => input.value)
      .join('');
    if (code.length < 6) {
      state.signIn.error = 'Enter all 6 digits.';
      render();
      digitInputs()
        .find((input) => !input.value)
        .focus();
      return;
    }
    await submitSignIn({}, async () => {
      const { email } = state.signIn;
      await api('/api/session/verify', { body: { email, code }, signedOut401: false });
      window.location.replace('/');
    });
  },
  addPerson: async (form) => {
    const { dialog } = state;
    if (dialog.busy) return;
    const note = form.elements.note.value.trim();
    // Counted in characters like the server does; maxlength would count emoji twice.
    if ([...note].length > NOTE_MAX_LENGTH) {
      dialog.error = `Keep the note to ${NOTE_MAX_LENGTH} characters or fewer.`;
      render();
      form.elements.note.focus();
      return;
    }
    Object.assign(dialog, { busy: true, error: '' });
    render();
    try {
      const { persona } = await api(PERSONAS_PATH, {
        body: { city: form.elements.city.value, note },
      });
      state.personas = [...(state.personas || []).filter(({ id }) => id !== persona.id), persona];
      state.peopleFilter = 'all';
      openDialog({ type: 'setup', persona, fresh: true });
    } catch (error) {
      dialog.busy = false;
      dialog.error =
        error.message ||
        (error.status
          ? 'The account wasn’t created. Try again.'
          : 'No answer from the server. Check the list for a new person before trying again.');
    }
    expirePersonas();
    show(loadPersonas());
  },
};

async function submitSignIn(changes, send) {
  if (state.signIn.busy) return;
  Object.assign(state.signIn, changes, { busy: true, error: '' });
  render();
  try {
    await send();
  } catch (error) {
    state.signIn.error =
      error.message ||
      (error.status ? 'Something went wrong. Try again.' : 'Can’t reach the server. Try again.');
  }
  state.signIn.busy = false;
  render();
}

root.addEventListener('submit', (event) => {
  event.preventDefault();
  forms[event.target.dataset.form](event.target);
});

const digitInputs = () => [...root.querySelectorAll('[data-digit]')];
const digitInput = (digit) => root.querySelector(`[data-digit="${digit}"]`);

/** Spreads typed, pasted or autofilled digits over the boxes from `first`. */
function enterDigits(first, text) {
  let digits = text.replace(/\D/g, '');
  if (digits.length >= 6) first = 1; // a whole code, wherever it was pasted
  digits = digits.slice(0, 7 - first);
  [...digits].forEach((value, index) => {
    digitInput(first + index).value = value;
  });
  if (digits) digitInput(Math.min(first + digits.length, 6)).focus();
}

root.addEventListener('input', (event) => {
  const input = event.target;
  if (input.name === 'city') {
    state.dialog.city = input.value;
    render();
  }
  if (input.dataset.thread) {
    state.drafts.set(Number(input.dataset.thread), input.value);
    render();
  }
  if (!input.dataset.digit) return;
  const text = input.value;
  input.value = '';
  enterDigits(Number(input.dataset.digit), text);
});

root.addEventListener('focusin', (event) => {
  if (event.target.dataset.digit) event.target.select();
});

root.addEventListener('keydown', (event) => {
  const digit = Number(event.target.dataset.digit);
  if (digit > 1 && event.key === 'Backspace' && !event.target.value) {
    digitInput(digit - 1).focus();
  }
});

function focusSignIn() {
  root.querySelector('[data-autofocus]').focus();
}

function renderSignIn() {
  render();
  focusSignIn();
}

// ---------- Start ----------

function startDashboard() {
  state.view = viewFor(window.location.pathname);
  window.addEventListener('popstate', () => {
    // A dialog that is still sending stays open over the page Back leads to.
    if (!state.dialog?.busy) state.dialog = null;
    const view = viewFor(window.location.pathname);
    const event = planInHistory();
    if (view === 'plans' && event) showPlan(event);
    else if (view === 'plans' && state.view === 'plans') showList();
    setView(view, { push: false });
    if (view === 'plans' && !event) focusList();
  });
  document.addEventListener('visibilitychange', poll);
  // The Details tab exists only while the side panel is hidden.
  window.matchMedia('(min-width: 1121px)').addEventListener('change', ({ matches }) => {
    if (!matches || state.tab !== 'details') return;
    state.tab = state.workspace?.requests.length ? 'requests' : 'chat';
    render();
  });
  render();
  poll();
}

if (window.location.pathname === '/sign-in') {
  state.view = 'signin';
  renderSignIn();
  // Someone who is still signed in goes straight to the dashboard.
  api('/api/session', { signedOut401: false }).then(
    () => window.location.replace('/'),
    () => {},
  );
} else {
  startDashboard();
}
