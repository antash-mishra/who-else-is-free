import React from 'react';

import { fireEvent, render, screen } from '@testing-library/react-native';

import EmailSignInForm from '@components/auth/EmailSignInForm';
import { InvitePrompt, ReportPrompt } from '@components/EventActionOverlay.prompts';
import type { EmailSignInFlow } from '@hooks/useEmailSignInFlow';

// The sheet host hands a new value down one commit late, so each input must show what
// was typed while its owner's value is still the old one. On Android the old value
// coming back moves the cursor.
const noop = () => undefined;
const flow = {
  view: 'email',
  email: 'ab@example.com',
  code: '',
  sentTo: '',
  error: null,
  isSending: false,
  isVerifying: false,
  resendSeconds: 0,
  showEmail: noop,
  reset: noop,
  changeEmail: noop,
  sendCode: async () => undefined,
  changeCode: noop,
  submitCode: async () => undefined,
} satisfies EmailSignInFlow;

const inputs: [string, React.ReactElement, string][] = [
  ['email sign-in', <EmailSignInForm key="e" flow={flow} onSignedIn={noop} />, 'Email address'],
  [
    'request to join',
    <InvitePrompt key="i" inviteMessage="ab" onInviteMessageChange={noop} onSendInvite={noop} />,
    'Share a short intro with the host',
  ],
  [
    'report',
    <ReportPrompt key="r" reportMessage="ab" onReportMessageChange={noop} onSubmitReport={noop} />,
    "Tell us why you're reporting this plan",
  ],
];

it.each(inputs)('%s keeps typed text while its owner catches up', (_name, element, label) => {
  render(element);
  fireEvent.changeText(screen.getByLabelText(label), 'aXb');
  expect(screen.getByLabelText(label).props.value).toBe('aXb');
});
