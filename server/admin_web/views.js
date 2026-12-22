// Turns the state in app.js into elements. Nothing here fetches or changes state.

import { h, icon } from './dom.js';
import { avatar, button, firstName, needsReply, timeAgo } from './parts.js';
import { openEvent, plansView } from './plans.js';
import { codeInbox, peopleView } from './people.js';

/** Characters allowed in a persona's note; the server has the same limit. */
export const NOTE_MAX_LENGTH = 120;

// ---------- Top bar ----------

export const SYNC_FAILED = 'Can’t reach the server. Retrying…';

function navLink(state, view, href, label, count) {
  return h(
    'a',
    {
      href,
      'data-act': 'view',
      'data-v': view,
      'aria-current': state.view === view ? 'page' : null,
    },
    label,
    count > 0 && h('span', { class: 'ad-count' }, count),
  );
}

function topBar(state) {
  const waiting = (state.events || []).filter(needsReply).length;
  let sync = 'Updating…';
  if (state.syncFailed) sync = SYNC_FAILED;
  else if (state.lastSync) sync = `Updated ${timeAgo(state.lastSync)}`;
  return [
    h(
      'header',
      { class: 'ad-top' },
      h(
        'div',
        { class: 'ad-brand', role: 'img', 'aria-label': 'weif admin' },
        logo(),
        h('span', { class: 'ad-brand-label' }, 'admin'),
      ),
      h(
        'nav',
        { class: 'ad-nav', 'aria-label': 'Admin sections' },
        navLink(state, 'plans', '/', 'Plans', waiting),
        navLink(state, 'people', '/people', 'People', 0),
      ),
      h(
        'div',
        { class: 'ad-top-end' },
        h('span', { class: `ad-sync${state.syncFailed ? ' failed' : ''}` }, sync),
        state.user &&
          h(
            'span',
            { class: 'ad-me' },
            avatar(state, state.user, 32),
            h('span', {}, firstName(state.user.name)),
          ),
        button(
          'ad-btn quiet sm ad-signout',
          'signout',
          { 'aria-label': 'Sign out' },
          icon('exit', 20),
          h('span', {}, 'Sign out'),
        ),
      ),
    ),
    // Narrow windows have no room for the text above, so a failure gets its own line.
    h('div', { class: 'ad-offline', key: 'offline' }, state.syncFailed && sync),
  ];
}

function logo(cls) {
  const svg = icon('logo');
  svg.setAttribute('viewBox', '0 0 187 67');
  if (cls) svg.setAttribute('class', cls);
  return svg;
}

// ---------- Sign in ----------

function signInView(state) {
  const { step, sent, error, busy } = state.signIn;
  const problem = error && h('div', { class: 'err', role: 'alert', key: 'err' }, error);
  const card =
    step === 'email'
      ? [
          h('h1', {}, 'Sign in to weif admin'),
          h('p', {}, 'We’ll email you a 6-digit code.'),
          h(
            'form',
            { 'data-form': 'signInEmail', key: 'email' },
            h('input', {
              class: 'ad-field',
              name: 'email',
              type: 'email',
              autocomplete: 'email',
              required: true,
              'aria-label': 'Email',
              value: state.signIn.email,
              'data-autofocus': true,
            }),
            problem,
            h(
              'button',
              { type: 'submit', class: 'ad-btn primary', 'aria-disabled': busy },
              'Send code',
            ),
            button('ad-btn quiet', 'haveCode', { disabled: busy }, 'I already have a code'),
          ),
        ]
      : [
          h('h1', {}, 'Check your email'),
          h(
            'p',
            {},
            sent
              ? 'If this email has access, we’ve sent a 6-digit code. It works for 10 minutes.'
              : 'Enter the latest 6-digit code we sent you. Codes work for 10 minutes.',
          ),
          h(
            'form',
            { 'data-form': 'signInCode', key: 'code' },
            h(
              'div',
              { class: 'ad-code', role: 'group', 'aria-label': '6-digit code' },
              [1, 2, 3, 4, 5, 6].map((digit) =>
                h('input', {
                  inputmode: 'numeric',
                  autocomplete: digit === 1 ? 'one-time-code' : 'off',
                  'aria-label': `Digit ${digit}`,
                  'data-digit': digit,
                  'data-autofocus': digit === 1,
                }),
              ),
            ),
            problem,
            h(
              'button',
              { type: 'submit', class: 'ad-btn primary', 'aria-disabled': busy },
              'Sign in',
            ),
            button('ad-btn quiet', 'signInBack', { disabled: busy }, 'Use a different email'),
          ),
          h(
            'p',
            { class: 'ad-signin-note', key: 'note' },
            'Only accounts with admin access can sign in. You stay signed in for 12 hours.',
          ),
        ];
  return h(
    'main',
    { class: 'ad-signin', key: 'signin' },
    h('div', { class: 'ad-signin-card' }, logo('logo'), card),
  );
}

// ---------- Dialogs ----------

/** How the server compares cities: spacing and case don't matter. */
const cityKey = (city) => city.trim().replace(/\s+/g, ' ').toLowerCase();

const dialogTitle = (text) => h('h2', { id: 'dialog-title', tabindex: -1 }, text);

function addDialog(state, dialog) {
  return h(
    'form',
    { 'data-form': 'addPerson' },
    dialogTitle('Add a person'),
    h(
      'p',
      { class: 'desc' },
      'This creates a new weif account. You’ll add their photo, name and plans in the app.',
    ),
    h('label', { class: 'lbl', for: 'new-city' }, 'City ', h('span', {}, '(optional)')),
    // No value attribute: the input keeps its own text, and app.js copies it
    // to dialog.city to mark the matching button.
    h('input', {
      id: 'new-city',
      name: 'city',
      class: 'ad-field',
      type: 'text',
      autocomplete: 'off',
      readonly: dialog.busy,
    }),
    // Keyed, so the fields after it stay put when the first city arrives.
    state.cities.length > 0 &&
      h(
        'div',
        { class: 'ad-options', role: 'group', 'aria-label': 'Cities you use', key: 'cities' },
        state.cities.map((city) =>
          button(
            'ad-chip',
            'newCity',
            {
              key: city,
              'data-v': city,
              'aria-pressed': cityKey(dialog.city) === cityKey(city),
              disabled: dialog.busy,
            },
            city,
          ),
        ),
      ),
    h(
      'label',
      { class: 'lbl', for: 'new-note' },
      'Note ',
      h('span', {}, `(optional, up to ${NOTE_MAX_LENGTH} characters, only you see it)`),
    ),
    h('input', {
      id: 'new-note',
      name: 'note',
      class: 'ad-field',
      type: 'text',
      autocomplete: 'off',
      placeholder: 'e.g. London running host',
      readonly: dialog.busy,
    }),
    h('div', { class: 'lbl' }, 'Login email'),
    h('div', { class: 'ad-email-box' }, h('span', {}, state.nextAliasEmail)),
    h('div', { class: 'hint' }, `Sign-in codes for this address arrive in ${state.baseEmail}.`),
    dialog.error && h('div', { class: 'err', role: 'alert', key: 'err' }, dialog.error),
    h(
      'div',
      { class: 'ad-dialog-acts', key: 'acts' },
      button('ad-btn secondary', 'close', { disabled: dialog.busy }, 'Cancel'),
      h(
        'button',
        { type: 'submit', class: 'ad-btn primary', 'aria-disabled': Boolean(dialog.busy) },
        dialog.busy ? 'Creating…' : 'Create account',
      ),
    ),
  );
}

function setupDialog(state, { persona, fresh }) {
  return [
    dialogTitle(fresh ? 'Account created' : 'Finish setting up'),
    h('p', { class: 'desc' }, 'Finish their profile on your phone.'),
    h(
      'ol',
      { class: 'ad-steps' },
      h(
        'li',
        {},
        h(
          'div',
          {},
          'In weif, sign out, then tap ',
          h('b', {}, 'Continue with email'),
          ' and enter:',
          h(
            'div',
            { class: 'ad-email-box' },
            h('span', {}, persona.email),
            button(
              'ad-btn secondary sm',
              'copyEmail',
              { 'data-id': persona.id },
              icon('copy', 16),
              'Copy',
            ),
          ),
        ),
      ),
      h('li', {}, h('div', {}, `Enter the 6-digit code sent to ${codeInbox(state, persona)}.`)),
      h('li', {}, 'Add a photo, name, age and gender.'),
      h('li', {}, 'Create their plans. They show up here straight away.'),
      h(
        'li',
        {},
        'Sign out of their account in the app, so their notifications don’t come to your phone.',
      ),
    ),
    h('div', { class: 'ad-dialog-acts one' }, button('ad-btn primary', 'close', {}, 'Done')),
  ];
}

function planMenuDialog(state) {
  const event = openEvent(state);
  return [
    dialogTitle(event.title),
    h(
      'ul',
      { class: 'ad-menu' },
      event.share_url && h('li', {}, button(null, 'copyLink', {}, 'Copy plan link')),
      h('li', {}, button(null, 'openInApp', {}, 'Edit in the app')),
    ),
  ];
}

const DIALOGS = { add: addDialog, setup: setupDialog, planMenu: planMenuDialog };

function dialogView(state) {
  const { dialog } = state;
  return h(
    'div',
    { class: 'ad-backdrop', 'data-act': 'backdrop', key: 'dialog' },
    h(
      'div',
      {
        class: 'ad-dialog',
        role: 'dialog',
        'aria-modal': true,
        'aria-labelledby': 'dialog-title',
        key: dialog.type,
      },
      h(
        'div',
        { class: 'ad-dialog-top' },
        button('', 'close', { 'aria-label': 'Close', disabled: dialog.busy }, icon('close', 14)),
      ),
      DIALOGS[dialog.type](state, dialog),
    ),
  );
}

// ---------- Page ----------

export function page(state) {
  let shell = [topBar(state), state.view === 'people' ? peopleView(state) : plansView(state)];
  if (state.view === 'signin') shell = signInView(state);
  const { toast } = state;
  // Narrow windows give an open plan the whole screen.
  const planOpen = state.view === 'plans' && !state.listOpen;
  return h(
    'div',
    { class: 'ad-app' },
    h(
      'div',
      {
        class: `ad-shell${planOpen ? ' plan-open' : ''}`,
        inert: Boolean(state.dialog),
        key: 'shell',
      },
      shell,
    ),
    state.dialog && dialogView(state),
    // Outside the shell, which is inert under a dialog. The text changes only when
    // the connection is lost or comes back, so each loss is announced once.
    h(
      'div',
      { class: 'ad-announce', role: 'status', key: 'announce' },
      state.view !== 'signin' && state.syncFailed && SYNC_FAILED,
    ),
    h(
      'div',
      { role: 'status', key: 'toasts' },
      toast &&
        h('div', { class: 'ad-toast', key: toast.id }, toast.ok && icon('ok', 16), toast.text),
    ),
  );
}
