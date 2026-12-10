import { useCallback, useRef, useState } from 'react';

import type { ClipboardPlanSheetProps } from '@components/ClipboardPlanSheet';
import {
  hasReceivedPlanLink,
  queuePlanLink,
  whenLaunchPlanLinksCaptured,
} from '@navigation/planLinks';
import { consumeClipboardPlanCheck } from '@services/clipboardPlanHandoff';
import { parsePlanLinkText } from '@utils/planLink';

import type { PasteEventPayload } from 'expo-clipboard';

/**
 * First iOS launch: offers to paste the plan link the web page copied when the
 * person tapped "Download on the App Store" (Apple has no install referrer).
 *
 * `offer()` resolves false straight away unless the clipboard check passes
 * (see `consumeClipboardPlanCheck`); otherwise once the sheet has closed: true
 * when a plan link was pasted and queued for the pending plan link opener,
 * false for Not now or any other pasted content. The pasted text is only parsed
 * here; it is never logged, stored or sent anywhere.
 */
export const useClipboardPlanPrompt = () => {
  const [visible, setVisible] = useState(false);
  const answeredRef = useRef(false);
  const codeRef = useRef<string | null>(null);
  const resolveRef = useRef<((opened: boolean) => void) | null>(null);

  const offer = useCallback(async (): Promise<boolean> => {
    // A link that opened the app wins; it must be known before deciding.
    await whenLaunchPlanLinksCaptured();
    const shouldOffer = await consumeClipboardPlanCheck({ skip: hasReceivedPlanLink() });
    if (!shouldOffer) return false;

    return new Promise<boolean>((resolve) => {
      answeredRef.current = false;
      codeRef.current = null;
      resolveRef.current = resolve;
      setVisible(true);
    });
  }, []);

  // UIPasteControl can report once per pasteboard item; only the first counts.
  const onPaste = useCallback((data: PasteEventPayload) => {
    if (answeredRef.current) return;
    answeredRef.current = true;
    codeRef.current = data.type === 'text' ? parsePlanLinkText(data.text) : null;
    setVisible(false);
  }, []);

  const onDismiss = useCallback(() => {
    if (answeredRef.current) return;
    answeredRef.current = true;
    setVisible(false);
  }, []);

  // Open the plan only once the sheet is gone: Event Details pushes and raises
  // its join sheet, which must not start under a sheet that is still closing.
  const onClosed = useCallback(() => {
    const resolve = resolveRef.current;
    resolveRef.current = null;
    if (!resolve) return;
    const code = codeRef.current;
    codeRef.current = null;
    if (code) queuePlanLink({ code, via: 'clipboard' });
    resolve(code != null);
  }, []);

  const sheetProps: ClipboardPlanSheetProps = { visible, onPaste, onDismiss, onClosed };

  return { offer, sheetProps };
};
