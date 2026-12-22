// Draws the Plans page: the list, the open plan and its details.

import { h, icon } from './dom.js';
import {
  avatar,
  button,
  cover,
  empty,
  firstName,
  joinParts,
  loadError,
  loading,
  messageTime,
  needsReply,
  planTime,
  planType,
  timeAgo,
  waitingIcons,
} from './parts.js';
import { nameOf } from './people.js';

export function visibleEvents(state) {
  return (state.events || []).filter(
    ({ host }) => state.personFilter === 'all' || String(host.id) === state.personFilter,
  );
}

/** The open plan: the loaded workspace, or its list entry until that arrives. */
export const openEvent = (state) => state.workspace?.event || state.openEvent;

// ---------- Plans: list ----------

function select(name, label, value, options) {
  return h(
    'select',
    { class: 'wa-select', 'data-change': name, 'data-value': value, 'aria-label': label },
    options.map(([key, text]) => h('option', { value: key, selected: key === value }, text)),
  );
}

/** Ready people, plus any host whose setup finished since People last loaded. */
export function hostOptions(state) {
  const hosts = new Map();
  for (const persona of state.personas || []) {
    if (persona.ready) hosts.set(String(persona.id), persona.name);
  }
  for (const { host } of state.events || []) hosts.set(String(host.id), nameOf(state, host));
  return [['all', 'Everyone'], ...hosts];
}

function planRow(state, event) {
  const { host } = event;
  return button(
    'wa-plan-row',
    'open',
    {
      key: event.id,
      'data-id': event.id,
      'aria-current': event.id === state.eventId ? 'true' : null,
    },
    h('span', { class: 'wa-thumb' }, cover(state, event.cover_url)),
    h(
      'span',
      {},
      h('span', { class: 't' }, event.title),
      h('span', { class: 'm' }, joinParts(planTime(event.starts_at), planType(event))),
      h(
        'span',
        { class: 'h' },
        avatar(state, host, 16),
        h('span', {}, joinParts(nameOf(state, host), host.city)),
      ),
    ),
    h('span', { class: 'signs' }, waitingIcons(event)),
  );
}

function planList(state, all) {
  if (!state.events) {
    return state.eventsFailed ? loadError('Plans didn’t load') : loading('Loading plans…');
  }
  if (!all.length) {
    return empty('No plans yet', 'Plans these people create in the app show up here.');
  }
  const group = (label, events) =>
    events.length > 0 && [
      h('h2', { class: 'wa-list-label', key: label }, label),
      events.map((event) => planRow(state, event)),
    ];
  return [
    group('Waiting for you', all.filter(needsReply)),
    group(
      'Up to date',
      all.filter((event) => !needsReply(event)),
    ),
  ];
}

function sidebar(state) {
  return h(
    'aside',
    { class: 'wa-side', 'aria-label': 'Plans' },
    h(
      'div',
      { class: 'wa-side-head' },
      select('personFilter', 'Host', state.personFilter, hostOptions(state)),
    ),
    h('div', { class: 'wa-list' }, planList(state, visibleEvents(state))),
  );
}

// ---------- Plans: the open plan ----------

const TABS = { requests: 'Requests', chat: 'Chat', details: 'Details' };

function tabButton(state, tab, count) {
  const selected = state.tab === tab;
  return button(
    tab === 'details' ? 'details-tab' : null,
    'tab',
    {
      role: 'tab',
      id: `tab-${tab}`,
      'data-v': tab,
      'aria-selected': selected,
      'aria-controls': 'plan-panel',
      tabindex: selected ? 0 : -1,
    },
    TABS[tab],
    count > 0 && h('span', { class: 'n' }, count),
  );
}

export const requestKey = (eventId, userId) => `${eventId}:${userId}`;

function decisionButton(state, event, user, act, style, label) {
  return button(
    `wa-btn ${style} sm`,
    act,
    {
      'data-id': user.id,
      'aria-label': `${label} ${nameOf(state, user)}`,
      'aria-disabled': state.deciding.has(requestKey(event.id, user.id)) || null,
    },
    label,
  );
}

function requestsBody(state, { event, requests }) {
  if (!requests.length) {
    return empty(
      'No join requests',
      `When someone asks to join ${event.title}, their request shows up here.`,
    );
  }
  return h(
    'div',
    { class: 'wa-requests' },
    requests.map((request) =>
      h(
        'article',
        { class: 'wa-request', key: request.user.id },
        avatar(state, request.user, 40),
        h(
          'div',
          {},
          h('h3', { class: 'n' }, nameOf(state, request.user)),
          h(
            'div',
            { class: 'm' },
            joinParts(
              `Asked ${timeAgo(request.created_at)}`,
              request.from_share && 'from a shared link',
            ),
          ),
          request.message && h('p', { class: 'intro' }, request.message),
          h(
            'div',
            { class: 'acts' },
            decisionButton(state, event, request.user, 'accept', 'primary', 'Accept'),
            decisionButton(state, event, request.user, 'decline', 'secondary', 'Decline'),
            decisionButton(state, event, request.user, 'report', 'quiet', 'Report & block'),
          ),
        ),
      ),
    ),
  );
}

const PAST_MEMBER = { id: 0, name: 'Past member', avatar_url: '' };

const activeConversation = (state, { conversations }) =>
  conversations.find(({ id }) => id === state.threadId) || conversations[0];

function message(state, msg, sender, own, showName) {
  if (msg.kind === 'system') return h('div', { class: 'wa-sys', key: msg.id }, msg.body);
  return h(
    'div',
    { class: `wa-msg${own ? ' own' : ''}`, key: msg.id },
    !own && avatar(state, sender, 28),
    h(
      'div',
      { class: 'col' },
      showName && h('div', { class: 'from' }, nameOf(state, sender)),
      h('div', { class: 'bubble' }, msg.body),
      h('div', { class: 'time' }, messageTime(msg.created_at)),
    ),
  );
}

function chatBody(state, workspace) {
  const { event, host, members, conversations } = workspace;
  const single = event.group_type === 'Single';
  const thread = activeConversation(state, workspace);
  if (!thread || (!members.length && !thread.messages.length)) {
    return empty(
      'No one has joined yet',
      `Once a request is accepted, the chat with ${single ? 'that person' : 'the group'} shows up here.`,
    );
  }

  const people = new Map(members.map((member) => [member.id, member]));
  if (thread.partner) people.set(thread.partner.id, thread.partner);
  let previous = null;
  const messages = thread.messages.map((msg) => {
    const system = msg.kind === 'system';
    const showName = !single && msg.sender_id !== host.id && previous !== msg.sender_id;
    previous = system ? null : msg.sender_id;
    const sender = people.get(msg.sender_id) || PAST_MEMBER;
    return message(state, msg, sender, msg.sender_id === host.id, showName);
  });

  return [
    single &&
      h(
        'div',
        { class: 'wa-threads', role: 'group', 'aria-label': 'Conversations', key: 'threads' },
        conversations.map(({ id, partner, unread }) =>
          button(
            'wa-thread',
            'thread',
            { key: id, 'data-id': id, 'aria-pressed': id === thread.id },
            avatar(state, partner || PAST_MEMBER, 28),
            nameOf(state, partner || PAST_MEMBER),
            unread > 0 && h('span', { class: 'dot', role: 'img', 'aria-label': 'Unread messages' }),
          ),
        ),
      ),
    h(
      'div',
      {
        class: 'wa-messages',
        role: 'log',
        'aria-label': 'Messages',
        tabindex: 0,
        key: `messages-${thread.id}`,
      },
      messages.length ? messages : empty('No messages yet', 'Messages in this chat show up here.'),
    ),
  ];
}

/** The message box, or why there is none. */
function composer(state, workspace) {
  const { event, host, members } = workspace;
  const thread = activeConversation(state, workspace);
  if (!thread || !members.length) return null;
  const closed = (text) => h('p', { class: 'wa-note', key: 'closed' }, text);
  if (event.starts_at && new Date(event.starts_at) < Date.now()) {
    return closed('This plan has started, so its chat is closed.');
  }
  const single = event.group_type === 'Single';
  if (single && !thread.partner) return closed('This chat is closed.');
  const to = single ? firstName(nameOf(state, thread.partner)) : 'the group';
  const label = `Message ${to} as ${firstName(nameOf(state, host))}`;
  const sending = state.sending.has(thread.id);
  return h(
    'form',
    // Its own box per chat, so switching never carries text over.
    { class: 'wa-composer', 'data-form': 'send', key: `composer-${thread.id}` },
    avatar(state, host, 32),
    h(
      'div',
      { class: 'box' },
      h(
        'textarea',
        {
          name: 'message',
          rows: 1,
          autocomplete: 'off',
          'data-thread': thread.id,
          'aria-label': label,
          placeholder: label,
          readonly: sending,
        },
        state.drafts.get(thread.id),
      ),
      h(
        'button',
        {
          type: 'submit',
          class: 'wa-send',
          'aria-label': 'Send',
          'aria-disabled': sending || !state.drafts.get(thread.id)?.trim() || null,
        },
        icon('send', 16),
      ),
    ),
  );
}

const infoRow = (name, text) =>
  text && h('div', { class: 'wa-info' }, icon(name, 20), h('span', {}, text));

const moreButton = (act, label, attrs) =>
  button('wa-icon-btn ghost', act, { 'aria-label': label, ...attrs }, icon('more', 18));

function contextPanel(state, inline) {
  const { workspace } = state;
  const event = openEvent(state);
  if (!event) return !inline && h('aside', { class: 'wa-context', 'aria-label': 'Plan details' });
  const going = workspace ? [workspace.host, ...workspace.members] : [];
  return h(
    inline ? 'div' : 'aside',
    {
      class: 'wa-context',
      'aria-label': inline ? null : 'Plan details',
      key: `details-${event.id}`,
    },
    h('div', { class: 'wa-cover' }, cover(state, event.cover_url)),
    h(
      'div',
      { class: 'wa-rows' },
      infoRow('person', event.audience_line),
      infoRow('lines', event.description),
    ),
    event.share_url &&
      h(
        'div',
        { key: 'link' },
        h('h2', { class: 'wa-h' }, 'Plan link'),
        h(
          'div',
          { class: 'wa-link' },
          h('span', {}, event.share_url.replace(/^https?:\/\//, '')),
          button('wa-btn secondary sm', 'copyLink', { 'aria-label': 'Copy plan link' }, 'Copy'),
        ),
      ),
    workspace &&
      h(
        'div',
        { key: 'going' },
        h('h2', { class: 'wa-h' }, 'Going ', h('span', { class: 'n' }, going.length)),
        going.map((person, index) =>
          h(
            'div',
            { class: 'wa-person', key: person.id },
            avatar(state, person, 32),
            h('div', { class: 'grow' }, h('div', { class: 'n' }, nameOf(state, person))),
            index === 0
              ? h('span', { class: 'wa-host-tag' }, 'Host')
              : moreButton('memberMenu', `Options for ${nameOf(state, person)}`, {
                  'data-id': person.id,
                }),
          ),
        ),
      ),
  );
}

function planHeader(state, event, host) {
  const { workspace } = state;
  const requests = workspace ? workspace.requests.length : event.pending_requests;
  const unread = workspace
    ? workspace.conversations.reduce((sum, conversation) => sum + conversation.unread, 0)
    : event.unread_messages;
  return h(
    'div',
    { class: 'wa-main-head' },
    h(
      'div',
      { class: 'wa-main-title' },
      backButton(),
      h(
        'div',
        {},
        h('h1', { tabindex: -1 }, event.title),
        h('div', { class: 'm' }, joinParts(planTime(event.starts_at), event.location_name)),
      ),
      workspace && moreButton('planMenu', 'Plan options'),
    ),
    h(
      'div',
      { class: 'wa-acting' },
      avatar(state, host, 20),
      h('span', {}, 'You’re acting as ', h('b', {}, nameOf(state, host))),
    ),
    state.tab &&
      h(
        'div',
        { class: 'wa-tabs', role: 'tablist', 'aria-label': 'Plan', key: 'tabs' },
        tabButton(state, 'requests', requests),
        tabButton(state, 'chat', unread),
        tabButton(state, 'details', 0),
      ),
  );
}

const backButton = () =>
  button('wa-icon-btn ghost wa-back', 'showList', { 'aria-label': 'All plans' }, icon('back', 18));

function mainPane(state) {
  const event = openEvent(state);
  const { workspace } = state;
  if (!event || state.workspaceGone) {
    return h(
      'section',
      { class: 'wa-main', 'aria-label': 'Plan', key: 'main-empty' },
      h('div', { class: 'wa-main-head' }, backButton()),
      state.workspaceGone &&
        empty(
          'This plan isn’t available',
          'It may have been deleted. Pick another plan from the list.',
        ),
    );
  }

  let body = null;
  if (!workspace) {
    body = state.workspaceFailed ? loadError('This plan didn’t load') : loading('Loading plan…');
  } else if (state.tab === 'requests') {
    body = requestsBody(state, workspace);
  } else if (state.tab === 'details') {
    body = contextPanel(state, true);
  } else {
    body = chatBody(state, workspace);
  }
  const chat = workspace && state.tab === 'chat';
  return h(
    'section',
    { class: 'wa-main', 'aria-label': event.title, key: `main-${event.id}` },
    planHeader(state, event, workspace?.host || state.openEvent.host),
    h(
      'div',
      {
        class: `wa-body${chat ? ' chat' : ''}`,
        key: `body-${state.tab}`,
        id: 'plan-panel',
        role: state.tab ? 'tabpanel' : null,
        'aria-labelledby': state.tab ? `tab-${state.tab}` : null,
      },
      body,
    ),
    chat && composer(state, workspace),
  );
}

export function plansView(state) {
  return h(
    'main',
    { class: `wa-plans${state.listOpen ? ' list-open' : ''}`, key: 'plans' },
    sidebar(state),
    mainPane(state),
    state.workspaceGone
      ? h('aside', { class: 'wa-context', 'aria-label': 'Plan details' })
      : contextPanel(state, false),
  );
}
