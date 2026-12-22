import { useCallback, useLayoutEffect, useRef, useState } from 'react';

/**
 * Value and change handler for a text input inside a hosted sheet when the text's
 * owner lives outside it. The sheet host passes the owner's new value down one commit
 * after the keystroke, and an input that sees its old value in between has its text
 * rewritten twice: Android then puts the cursor one place back when typing mid-text.
 * The typed text is kept here, next to the input. Changes the owner makes itself,
 * such as clearing the text, still come through.
 */
export const useSheetTextInput = (value: string, onChangeText: (text: string) => void) => {
  const [text, setText] = useState(value);
  // Typed texts the owner hasn't handed back yet, oldest first.
  const pending = useRef<string[]>([]);

  useLayoutEffect(() => {
    const echoed = pending.current.lastIndexOf(value);
    if (echoed >= 0) {
      pending.current.splice(0, echoed + 1);
      return;
    }
    pending.current = [];
    setText(value);
  }, [value]);

  const handleChangeText = useCallback(
    (next: string) => {
      pending.current.push(next);
      setText(next);
      onChangeText(next);
    },
    [onChangeText],
  );

  return { value: text, onChangeText: handleChangeText };
};
