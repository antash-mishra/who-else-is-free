// Draws the dialogs for removing or reporting someone and deleting a plan. Each
// keeps its own copy of who and what it is about, so a refresh behind it can't
// change that.

import { h } from './dom.js';
import { button, dialogTitle, firstName } from './parts.js';
import { nameOf } from './people.js';

/** Characters allowed in a report's reason; the server has the same limit. */
export const REASON_MAX_LENGTH = 2000;

const menu = (...items) => h('div', { class: 'wa-menu' }, ...items);

const menuItem = (act, label, cls = '') => button(`wa-menu-item${cls}`, act, {}, label);

function planMenu(_state, { event }) {
  return [
    dialogTitle(event.title),
    menu(
      event.share_url && menuItem('copyLink', 'Copy plan link'),
      menuItem('deletePlan', 'Delete plan', ' danger'),
    ),
  ];
}

function memberMenu(state, { user }) {
  return [
    dialogTitle(nameOf(state, user)),
    menu(menuItem('removeMember', 'Remove from plan'), menuItem('report', 'Report & block')),
  ];
}

/** The end of every confirmation: what went wrong, if anything, and the buttons. */
function confirmation(dialog, label, busyLabel) {
  return [
    dialog.error && h('div', { class: 'err', role: 'alert', key: 'err' }, dialog.error),
    h(
      'div',
      { class: 'wa-dialog-acts', key: 'acts' },
      button('wa-btn secondary', 'close', { disabled: dialog.busy }, 'Cancel'),
      h(
        'button',
        { type: 'submit', class: 'wa-btn primary', 'aria-disabled': Boolean(dialog.busy) },
        dialog.busy ? busyLabel : label,
      ),
    ),
  ];
}

function removeDialog(state, dialog) {
  const host = firstName(nameOf(state, dialog.host));
  return h(
    'form',
    { 'data-form': 'removeMember' },
    dialogTitle(`Remove ${nameOf(state, dialog.user)}?`),
    h(
      'p',
      { class: 'desc' },
      `They leave this plan and its chat. They can still ask to join ${host}’s plans.`,
    ),
    confirmation(dialog, 'Remove', 'Removing…'),
  );
}

function reportDialog(state, dialog) {
  const host = firstName(nameOf(state, dialog.host));
  const effect = dialog.pending
    ? `Their requests to ${host} are declined and they can’t ask again.`
    : `They’re removed from all of ${host}’s plans and can’t join them again.`;
  return h(
    'form',
    { 'data-form': 'report' },
    dialogTitle(`Report & block ${nameOf(state, dialog.user)}?`),
    h(
      'p',
      { class: 'desc' },
      `${effect} Your other people aren’t affected. You can’t undo this here.`,
    ),
    h('label', { class: 'lbl', for: 'report-reason' }, 'What happened?'),
    // Always drawn empty: the box keeps its own text through redraws.
    h('textarea', {
      id: 'report-reason',
      name: 'reason',
      class: 'wa-field wa-reason',
      autocomplete: 'off',
      readonly: dialog.busy,
    }),
    confirmation(dialog, 'Report & block', 'Sending…'),
  );
}

function deleteDialog(_state, dialog) {
  return h(
    'form',
    { 'data-form': 'deletePlan' },
    dialogTitle('Delete this plan?'),
    h(
      'p',
      { class: 'desc' },
      'Everyone who joined is told it was deleted, and its chat closes. This can’t be undone.',
    ),
    confirmation(dialog, 'Delete plan', 'Deleting…'),
  );
}

export const SAFETY_DIALOGS = {
  planMenu,
  memberMenu,
  removeMember: removeDialog,
  report: reportDialog,
  deletePlan: deleteDialog,
};
