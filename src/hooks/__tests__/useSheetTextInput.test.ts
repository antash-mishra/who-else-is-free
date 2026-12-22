import { act, renderHook } from '@testing-library/react-native';

import { useSheetTextInput } from '../useSheetTextInput';

const setup = (initial = 'abc') => {
  const onChangeText = jest.fn();
  const hook = renderHook(
    ({ value }: { value: string }) => useSheetTextInput(value, onChangeText),
    { initialProps: { value: initial } },
  );
  const type = (text: string) => act(() => hook.result.current.onChangeText(text));
  return { ...hook, onChangeText, type };
};

describe('useSheetTextInput', () => {
  it('shows the typed text while the owner still has the old value', () => {
    const { result, rerender, onChangeText, type } = setup();
    type('abXc');
    expect(onChangeText).toHaveBeenCalledWith('abXc');
    rerender({ value: 'abc' });
    expect(result.current.value).toBe('abXc');
  });

  it('ignores the owner catching up with earlier typing', () => {
    const { result, rerender, type } = setup();
    type('abXc');
    type('abXYc');
    rerender({ value: 'abXc' });
    expect(result.current.value).toBe('abXYc');
    rerender({ value: 'abXYc' });
    expect(result.current.value).toBe('abXYc');
  });

  it('takes a value the owner sets itself', () => {
    const { result, rerender, type } = setup();
    type('abXc');
    rerender({ value: 'abXc' });
    rerender({ value: '' });
    expect(result.current.value).toBe('');
  });

  it('clears when the owner returns to an earlier typed text', () => {
    const { result, rerender, type } = setup('');
    type('a');
    rerender({ value: 'a' });
    type('ab');
    rerender({ value: 'ab' });
    rerender({ value: 'a' });
    expect(result.current.value).toBe('a');
  });
});
