import { Linking, Platform } from 'react-native';

import { act, renderHook } from '@testing-library/react-native';

import { useDiscoverLocationSheet } from '../useDiscoverLocationSheet';

import type { DiscoverLocationMode } from '../useDiscoverLocation';
import type { EnsurePositionResult } from '../useViewerLocation';

type Permission = 'granted' | 'denied' | 'undetermined' | null;

const setup = ({
  mode = 'approximate' as DiscoverLocationMode,
  permission = 'denied' as Permission,
  isPromptBlocked = false,
  coords = mode === 'precise' ? { latitude: 53.35, longitude: -6.26 } : null,
  ensureResult = 'ok' as EnsurePositionResult,
}: {
  mode?: DiscoverLocationMode;
  permission?: Permission;
  isPromptBlocked?: boolean;
  coords?: { latitude: number; longitude: number } | null;
  ensureResult?: EnsurePositionResult;
} = {}) => {
  const setNearbyEnabled = jest.fn();
  const requestPermission = jest.fn().mockResolvedValue(undefined);
  const ensurePosition = jest.fn().mockResolvedValue(ensureResult);
  const hook = renderHook(() =>
    useDiscoverLocationSheet({
      discoverLocation: { mode, setNearbyEnabled },
      viewerLocation: { coords, permission, isPromptBlocked, requestPermission, ensurePosition },
    }),
  );
  return { ...hook, setNearbyEnabled, requestPermission, ensurePosition };
};

describe('useDiscoverLocationSheet', () => {
  let openSettings: jest.SpyInstance;

  beforeEach(() => {
    openSettings = jest.spyOn(Linking, 'openSettings').mockResolvedValue(undefined);
  });

  afterEach(() => {
    openSettings.mockRestore();
  });

  it('is active only in precise mode', () => {
    expect(setup({ mode: 'precise', permission: 'granted' }).result.current.isNearbyActive).toBe(
      true,
    );
    expect(setup({ mode: 'approximate' }).result.current.isNearbyActive).toBe(false);
    expect(setup({ mode: 'none' }).result.current.isNearbyActive).toBe(false);
  });

  it('switches Nearby off when it is on, without a sheet', () => {
    const { result, setNearbyEnabled } = setup({ mode: 'precise', permission: 'granted' });

    act(() => result.current.onChipPress());

    expect(setNearbyEnabled).toHaveBeenCalledWith(false);
    expect(result.current.sheetProps.visible).toBe(false);
  });

  it('switches Nearby back on when permission is granted, without a sheet', () => {
    const { result, setNearbyEnabled, ensurePosition } = setup({
      mode: 'approximate',
      permission: 'granted',
      coords: { latitude: 53.35, longitude: -6.26 },
    });

    act(() => result.current.onChipPress());

    expect(setNearbyEnabled).toHaveBeenCalledWith(true);
    expect(ensurePosition).not.toHaveBeenCalled();
    expect(result.current.sheetProps.visible).toBe(false);
  });

  describe("granted but no position (the phone's Location switch was off)", () => {
    const originalOS = Platform.OS;
    afterEach(() => {
      Platform.OS = originalOS;
    });

    it.each(['android', 'ios'] as const)(
      'shows the "Location is off for weif" sheet on %s while the switch is off',
      async (os) => {
        Platform.OS = os;
        const { result, setNearbyEnabled, ensurePosition } = setup({
          mode: 'approximate',
          permission: 'granted',
          ensureResult: 'services-off',
        });

        await act(async () => result.current.onChipPress());

        expect(setNearbyEnabled).toHaveBeenCalledWith(true);
        expect(ensurePosition).toHaveBeenCalledTimes(1);
        expect(result.current.sheetProps.visible).toBe(true);
        expect(result.current.sheetProps.variant).toBe('settings');
      },
    );

    it("opens Android's Location settings, where the switch is", async () => {
      Platform.OS = 'android';
      const sendIntent = jest.spyOn(Linking, 'sendIntent').mockResolvedValue(undefined);
      const { result } = setup({
        mode: 'approximate',
        permission: 'granted',
        ensureResult: 'services-off',
      });

      await act(async () => result.current.onChipPress());
      act(() => result.current.sheetProps.onConfirm());
      act(() => result.current.sheetProps.onClosed?.());

      expect(sendIntent).toHaveBeenCalledWith('android.settings.LOCATION_SOURCE_SETTINGS');
      expect(openSettings).not.toHaveBeenCalled();
      sendIntent.mockRestore();
    });

    it("opens weif's Settings page on iOS", async () => {
      Platform.OS = 'ios';
      const { result } = setup({
        mode: 'approximate',
        permission: 'granted',
        ensureResult: 'services-off',
      });

      await act(async () => result.current.onChipPress());
      act(() => result.current.sheetProps.onConfirm());
      act(() => result.current.sheetProps.onClosed?.());

      expect(openSettings).toHaveBeenCalledTimes(1);
    });

    it('stays quiet when the position comes back', async () => {
      Platform.OS = 'ios';
      const { result } = setup({ mode: 'approximate', permission: 'granted', ensureResult: 'ok' });

      await act(async () => result.current.onChipPress());

      expect(result.current.sheetProps.visible).toBe(false);
    });
  });

  it('explains, then asks the system only once the sheet has closed', () => {
    const { result, requestPermission, setNearbyEnabled } = setup();

    act(() => result.current.onChipPress());
    expect(result.current.sheetProps.visible).toBe(true);
    expect(result.current.sheetProps.variant).toBe('permission');
    expect(setNearbyEnabled).not.toHaveBeenCalled();

    act(() => result.current.sheetProps.onConfirm());
    expect(result.current.sheetProps.visible).toBe(false);
    expect(requestPermission).not.toHaveBeenCalled();

    act(() => result.current.sheetProps.onClosed());
    expect(requestPermission).toHaveBeenCalledTimes(1);
    expect(openSettings).not.toHaveBeenCalled();
  });

  it('asks the same way when no location is available at all', () => {
    const { result, requestPermission } = setup({ mode: 'none', permission: 'undetermined' });

    act(() => result.current.onChipPress());
    expect(result.current.sheetProps.variant).toBe('permission');
    act(() => result.current.sheetProps.onConfirm());
    act(() => result.current.sheetProps.onClosed());

    expect(requestPermission).toHaveBeenCalledTimes(1);
  });

  it('does nothing when the sheet is closed', () => {
    const { result, requestPermission } = setup();

    act(() => result.current.onChipPress());
    act(() => result.current.sheetProps.onClose());
    act(() => result.current.sheetProps.onClosed());

    expect(requestPermission).not.toHaveBeenCalled();
    expect(openSettings).not.toHaveBeenCalled();
  });

  it('shows the Settings variant after a refusal and opens Settings once closed', () => {
    const { result, requestPermission } = setup({ isPromptBlocked: true });

    act(() => result.current.onChipPress());
    expect(result.current.sheetProps.visible).toBe(true);
    expect(result.current.sheetProps.variant).toBe('settings');

    act(() => result.current.sheetProps.onConfirm());
    expect(openSettings).not.toHaveBeenCalled();
    act(() => result.current.sheetProps.onClosed());

    expect(openSettings).toHaveBeenCalledTimes(1);
    expect(requestPermission).not.toHaveBeenCalled();
  });
});
