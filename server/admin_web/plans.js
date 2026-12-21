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
  planTime,
  planType,
  requestAndMessageFlags,
  timeAgo,
} from './parts.js';
import { nameOf } from './people.js';

export const needsReply = (event) => event.pending_requests > 0 || event.unread_messages > 0;

export function visibleEvents(state) {
  return (state.events || []).filter(
    ({ host }) =>
      (state.personFilter === 'all' || String(host.id) === state.personFilter) &&
      (state.cityFilter === 'all' || host.city === state.cityFilter),
  );
}

/** The open plan: the loaded workspace, or its list entry until that arrives. */
export const openEvent = (state) => state.workspace?.event || state.openEvent;

// ---------- Plans: list ----------

function select(name, label, value, options) {
  return h(
    'select',
    { class: 'ad-select', 'data-change': name, 'data-value': value, 'aria-label': label },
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
  const flags = requestAndMessageFlags(
    event.pending_requests,
    event.unread_messages,
    `${event.unread_messages} new`,
  );
  return button(
    'ad-plan-row',
    'open',
    {
      key: event.id,
      'data-id': event.id,
      'aria-current': event.id === state.eventId ? 'true' : null,
    },
    h('span', { class: 'ad-thumb' }, cover(state, event.cover_url)),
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
      flags.length > 0 && h('span', { class: 'ad-plan-flags' }, flags),
    ),
  );
}

function planList(state, all) {
  const busy = all.filter(needsReply);
  if (!state.events) {
    return state.eventsFailed ? loadError('Plans didn’t load') : loading('Loading plans…');
  }
  if (state.listFilter === 'attention') {
    if (busy.length) return busy.map((event) => planRow(state, event));
    if (state.events.length) {
      return empty(
        'You’re all caught up',
        'New join requests and messages for these plans show up here.',
      );
    }
  }
  if (!all.length) {
    return empty('No plans yet', 'Plans these people create in the app show up here.');
  }
  const group = (label, events) =>
    events.length > 0 && [
      h('div', { class: 'ad-list-label', key: label }, label),
      events.map((event) => planRow(state, event)),
    ];
  return [
    group('Waiting for you', busy),
    group(
      'Up to date',
      all.filter((event) => !needsReply(event)),
    ),
  ];
}

function sidebar(state) {
  const all = visibleEvents(state);
  const segment = (value, label, count) =>
    button(
      null,
      'listFilter',
      { 'data-v': value, 'aria-pressed': state.listFilter === value },
      label,
      h('span', { class: 'n' }, count),
    );
  const cities = [['all', 'All cities'], ...state.cities.map((city) => [city, city])];
  return h(
    'aside',
    { class: 'ad-side', 'aria-label': 'Plans' },
    h(
      'div',
      { class: 'ad-side-head' },
      h(
        'div',
        { class: 'ad-seg', role: 'group', 'aria-label': 'Show' },
        segment('attention', 'Needs reply', all.filter(needsReply).length),
        segment('all', 'All plans', all.length),
      ),
      h(
        'div',
        { class: 'ad-side-filters' },
        select('personFilter', 'Host', state.personFilter, hostOptions(state)),
        select('cityFilter', 'City', state.cityFilter, cities),
      ),
    ),
    h('div', { class: 'ad-list' }, planList(state, all)),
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
    count > 0 && h('span', { class: `ad-count${tab === 'chat' ? ' unread' : ''}` }, count),
  );
}

function requestsBody(state, { event, requests }) {
  if (!requests.length) {
    return empty(
      'No requests waiting',
      `When someone asks to join ${event.title}, their request shows up here.`,
    );
  }
  return h(
    'div',
    { class: 'ad-requests' },
    requests.map((request) =>
      h(
        'article',
        { class: 'ad-request', key: request.user.id },
        avatar(state, request.user, 40),
        h(
          'div',
          {},
          h('div', { class: 'n' }, nameOf(state, request.user)),
          h(
            'div',
            { class: 'm' },
            `Asked ${timeAgo(request.created_at)}`,
            request.from_share && [' · ', h('span', { class: 'src' }, 'from a shared link')],
          ),
          request.message && h('div', { class: 'intro' }, request.message),
        ),
      ),
    ),
  );
}

const PAST_MEMBER = { id: 0, name: 'Past member', avatar_url: '' };

const activeConversation = (state, { conversations }) =>
  conversations.find(({ id }) => id === state.threadId) || conversations[0];

function message(state, msg, sender, own, showName) {
  if (msg.kind === 'system') return h('div', { class: 'ad-sys', key: msg.id }, msg.body);
  return h(
    'div',
    { class: `ad-msg${own ? ' own' : ''}`, key: msg.id },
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
        { class: 'ad-threads', role: 'group', 'aria-label': 'Conversations', key: 'threads' },
        conversations.map(({ id, partner, unread }) =>
          button(
            'ad-thread',
            'thread',
            { key: id, 'data-id': id, 'aria-pressed': id === thread.id },
            avatar(state, partner || PAST_MEMBER, 28),
            nameOf(state, partner || PAST_MEMBER),
            unread > 0 && h('span', { class: 'dot', role: 'img', 'aria-label': 'unread' }),
          ),
        ),
      ),
    h(
      'div',
      {
        class: 'ad-messages',
        role: 'log',
        'aria-label': 'Messages',
        tabindex: 0,
        key: `messages-${thread.id}`,
      },
      messages.length ? messages : empty('No messages yet', 'Messages in this chat show up here.'),
    ),
  ];
}

const infoRow = (name, text) =>
  text && h('div', { class: 'ad-info' }, icon(name, 20), h('span', {}, text));

function contextPanel(state, inline) {
  const { workspace } = state;
  const event = openEvent(state);
  if (!event) return !inline && h('aside', { class: 'ad-context', 'aria-label': 'Plan details' });
  const going = workspace ? [workspace.host, ...workspace.members] : [];
  return h(
    inline ? 'div' : 'aside',
    {
      class: 'ad-context',
      'aria-label': inline ? null : 'Plan details',
      key: `details-${event.id}`,
    },
    h(
      'div',
      { class: 'ad-cover' },
      cover(state, event.cover_url),
      h('span', { class: 'badge' }, planType(event)),
    ),
    h(
      'div',
      { class: 'ad-rows' },
      infoRow('clock', planTime(event.starts_at)),
      infoRow('pin', event.location_name),
      infoRow('person', event.audience_line),
      infoRow('lines', event.description),
    ),
    event.share_url &&
      h(
        'div',
        { key: 'link' },
        h('h2', { class: 'ad-h' }, 'Plan link'),
        h(
          'div',
          { class: 'ad-link' },
          h('span', {}, event.share_url.replace(/^https?:\/\//, '')),
          button('ad-btn secondary sm', 'copyLink', { 'aria-label': 'Copy plan link' }, 'Copy'),
        ),
      ),
    workspace &&
      h(
        'div',
        { key: 'going' },
        h('h2', { class: 'ad-h' }, 'Going ', h('span', { class: 'n' }, going.length)),
        going.map((person, index) =>
          h(
            'div',
            { class: 'ad-person', key: person.id },
            avatar(state, person, 32),
            h('div', { class: 'grow' }, h('div', { class: 'n' }, nameOf(state, person))),
            index === 0 && h('span', { class: 'ad-host-tag' }, 'Host'),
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
    { class: 'ad-main-head' },
    h(
      'div',
      { class: 'ad-main-title' },
      backButton(),
      h(
        'div',
        {},
        h('h1', { tabindex: -1 }, event.title),
        h('div', { class: 'm' }, joinParts(planTime(event.starts_at), event.location_name)),
      ),
      h(
        'div',
        { class: 'acts' },
        event.share_url &&
          button(
            'ad-icon-btn',
            'copyLink',
            { key: 'copy', 'aria-label': 'Copy plan link', title: 'Copy plan link' },
            icon('share', 17),
          ),
        button(
          'ad-icon-btn',
          'planMenu',
          { key: 'menu', 'aria-label': 'More actions', title: 'More actions' },
          icon('dots', 18),
        ),
      ),
    ),
    h(
      'div',
      { class: 'ad-acting' },
      avatar(state, host, 32),
      h(
        'div',
        {},
        h('div', { class: 'who' }, 'You’re acting as ', h('b', {}, nameOf(state, host))),
        h(
          'div',
          { class: 'sub' },
          `This is the plan as ${firstName(host.name) || nameOf(state, host)} sees it in the app.`,
        ),
      ),
    ),
    state.tab &&
      h(
        'div',
        { class: 'ad-tabs', role: 'tablist', 'aria-label': 'Plan', key: 'tabs' },
        tabButton(state, 'requests', requests),
        tabButton(state, 'chat', unread),
        tabButton(state, 'details', 0),
      ),
  );
}

const backButton = () =>
  button('ad-icon-btn ghost ad-back', 'showList', { 'aria-label': 'All plans' }, icon('back', 18));

function mainPane(state) {
  const event = openEvent(state);
  const { workspace } = state;
  if (!event || state.workspaceGone) {
    let content = null;
    if (state.workspaceGone) {
      content = empty(
        'This plan isn’t available',
        'It may have been deleted. Pick another plan from the list.',
      );
    } else if (state.events) {
      const text = 'Plans these people create in the app show up here.';
      content = empty('No plans yet', text);
    }
    return h(
      'section',
      { class: 'ad-main', 'aria-label': 'Plan', key: 'main-empty' },
      h('div', { class: 'ad-main-head' }, backButton()),
      content,
    );
  }

  let body = null;
  let note = false;
  if (!workspace) {
    body = state.workspaceFailed ? loadError('This plan didn’t load') : loading('Loading plan…');
  } else if (state.tab === 'requests') {
    body = requestsBody(state, workspace);
    note = workspace.requests.length > 0;
  } else if (state.tab === 'details') {
    body = contextPanel(state, true);
  } else {
    body = chatBody(state, workspace);
    note = workspace.members.length > 0;
  }
  const chat = workspace && state.tab === 'chat';
  return h(
    'section',
    { class: 'ad-main', 'aria-label': event.title, key: `main-${event.id}` },
    planHeader(state, event, workspace?.host || state.openEvent.host),
    h(
      'div',
      {
        class: `ad-body${chat ? ' chat' : ''}`,
        key: `body-${state.tab}`,
        id: 'plan-panel',
        role: state.tab ? 'tabpanel' : null,
        'aria-labelledby': state.tab ? `tab-${state.tab}` : null,
      },
      body,
    ),
    note &&
      h(
        'p',
        { class: 'ad-note', key: 'note' },
        'Replying from the dashboard is coming soon. Use the app for now.',
      ),
  );
}

export function plansView(state) {
  return h(
    'main',
    { class: `ad-plans${state.listOpen ? ' list-open' : ''}`, key: 'plans' },
    sidebar(state),
    mainPane(state),
    state.workspaceGone
      ? h('aside', { class: 'ad-context', 'aria-label': 'Plan details' })
      : contextPanel(state, false),
  );
}
