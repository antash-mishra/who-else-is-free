// Draws the People page.

import { h, icon } from './dom.js';
import { avatar, button, empty, loadError, loading, needsReply, plural } from './parts.js';

const personaLabel = (persona) => {
  if (persona.ready) return persona.name;
  return persona.note || (persona.city ? `${persona.city} host` : 'New person');
};

/** Accounts have no name until their setup in the app is finished. */
export function nameOf(state, person) {
  if (person.name) return person.name;
  const persona = state.personas?.find(({ id }) => id === person.id);
  return persona ? personaLabel(persona) : 'No name yet';
}

/**
 * Sign-in codes for a +weif alias arrive in the inbox it was made from, which
 * may no longer be the one new people get.
 */
export const codeInbox = (persona) => persona.email.replace(/\+weif\d+@/, '@');

// ---------- People ----------

function personRow(state, persona) {
  const label = personaLabel(persona);
  const waiting = (state.events || []).filter(
    (event) => event.host.id === persona.id && needsReply(event),
  );
  const dash = () => h('span', { class: 'ad-dash' }, '–');
  // The whole row is a mouse target; the name is the keyboard one.
  return h(
    'tr',
    { class: 'row', 'data-act': 'person', 'data-id': persona.id, key: persona.id },
    h(
      'td',
      {},
      h(
        'div',
        { class: 'who' },
        avatar(state, persona.ready ? persona : { ...persona, name: '?' }, 40),
        h(
          'div',
          {},
          button(`n${persona.ready ? '' : ' pending'}`, 'person', { 'data-id': persona.id }, label),
          h(
            'div',
            { class: 'e' },
            h('span', { class: 'txt' }, persona.email),
            button(
              'ad-copy-inline',
              'copyEmail',
              { 'data-id': persona.id, 'aria-label': `Copy login email for ${label}` },
              icon('copy', 16),
            ),
          ),
        ),
      ),
    ),
    h('td', { class: 'hide-sm' }, persona.city || dash()),
    h(
      'td',
      {},
      persona.ready
        ? h('span', { class: 'ad-status' }, 'Ready')
        : h('span', { class: 'ad-status setup' }, 'Not set up'),
    ),
    h(
      'td',
      { class: 'hide-sm' },
      persona.plan_count ? h('span', { class: 'ad-num' }, persona.plan_count) : dash(),
    ),
    h(
      'td',
      {},
      h(
        'div',
        { class: 'ad-waiting' },
        waiting.length
          ? h(
              'span',
              { class: 'ad-num' },
              plural(waiting.length, 'plan', 'plans'),
              // Phones hide the column heading that says so.
              h('span', { class: 'show-sm' }, ' waiting for you'),
            )
          : state.events && dash(),
      ),
    ),
  );
}

function peopleTable(state) {
  if (!state.personas) {
    return state.personasFailed ? loadError('People didn’t load') : loading('Loading people…');
  }
  if (!state.personas.length) {
    return empty(
      'No people yet',
      'Add a person to create their weif account, then set it up in the app.',
    );
  }
  const rows = state.personas.filter((persona) => state.peopleFilter !== 'setup' || !persona.ready);
  if (!rows.length) return empty('No one here yet', 'People you add for this filter show up here.');
  return h(
    'table',
    { class: 'ad-table' },
    h(
      'thead',
      {},
      h(
        'tr',
        {},
        h('th', { scope: 'col' }, 'Person'),
        h('th', { scope: 'col', class: 'hide-sm' }, 'City'),
        h('th', { scope: 'col' }, 'Status'),
        h('th', { scope: 'col', class: 'hide-sm' }, 'Plans'),
        h('th', { scope: 'col' }, 'Waiting for you'),
      ),
    ),
    h(
      'tbody',
      {},
      rows.map((persona) => personRow(state, persona)),
    ),
  );
}

export function peopleView(state) {
  const personas = state.personas || [];
  const chip = (value, label, count) =>
    button(
      'ad-chip',
      'peopleFilter',
      { key: value, 'data-v': value, 'aria-pressed': state.peopleFilter === value },
      label,
      h('span', { class: 'n' }, count),
    );
  const pending = personas.filter(({ ready }) => !ready).length;
  const canAdd = Boolean(state.baseEmail);
  return h(
    'main',
    { class: 'ad-people', key: 'people' },
    h(
      'div',
      { class: 'ad-page-head' },
      h(
        'div',
        {},
        h('h1', {}, 'People'),
        h(
          'p',
          {},
          'Each person is a separate weif account that you run. Click someone to see their plans.',
        ),
      ),
      h(
        'div',
        { class: 'ad-page-head-act' },
        button(
          'ad-btn primary',
          'addPerson',
          { disabled: !canAdd, 'aria-describedby': state.personas && !canAdd ? 'add-off' : null },
          icon('plus', 15),
          'Add person',
        ),
        state.personas &&
          !canAdd &&
          h('p', { id: 'add-off' }, 'Set PERSONA_BASE_EMAIL on the server to add people.'),
      ),
    ),
    personas.length > 0 &&
      h(
        'div',
        {
          class: 'ad-people-filters',
          role: 'group',
          'aria-label': 'Filter people',
          key: 'filters',
        },
        chip('all', 'All', personas.length),
        pending > 0 && chip('setup', 'Not set up', pending),
      ),
    h('div', { class: 'ad-people-main', key: 'people-main' }, peopleTable(state)),
  );
}
