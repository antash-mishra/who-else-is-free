import { Platform } from 'react-native';

import { requireOptionalNativeModule } from 'expo-modules-core';
import * as SecureStore from 'expo-secure-store';

import {
  consumeInstallReferrerPlanCode,
  INSTALL_REFERRER_CHECKED_KEY,
  INSTALL_REFERRER_TIMEOUT_MS,
} from '@services/installReferrer';

jest.mock('expo-modules-core', () => ({ requireOptionalNativeModule: jest.fn() }));
jest.mock('@services/logger', () => ({
  logger: { warn: jest.fn(), error: jest.fn(), log: jest.fn() },
}));

const mockRequireOptional = requireOptionalNativeModule as jest.Mock;
const getInstallReferrer = jest.fn();
const originalOS = Platform.OS;

const setOS = (os: typeof Platform.OS) => {
  Object.defineProperty(Platform, 'OS', { configurable: true, get: () => os });
};

beforeEach(async () => {
  jest.clearAllMocks();
  setOS('android');
  mockRequireOptional.mockReturnValue({ getInstallReferrer });
  await SecureStore.deleteItemAsync(INSTALL_REFERRER_CHECKED_KEY);
});

afterAll(() => setOS(originalOS));

it('returns the plan code on the first launch only', async () => {
  getInstallReferrer.mockResolvedValue('utm_source=weifapp&plan%3Dx7Kq2m');

  await expect(consumeInstallReferrerPlanCode()).resolves.toBe('x7Kq2m');
  await expect(consumeInstallReferrerPlanCode()).resolves.toBeNull();
  expect(getInstallReferrer).toHaveBeenCalledTimes(1);
});

it('marks organic installs as checked without a plan', async () => {
  getInstallReferrer.mockResolvedValue('utm_source=google-play&utm_medium=organic');

  await expect(consumeInstallReferrerPlanCode()).resolves.toBeNull();
  await expect(SecureStore.getItemAsync(INSTALL_REFERRER_CHECKED_KEY)).resolves.toBe('1');
});

it('is a no-op on iOS', async () => {
  setOS('ios');

  await expect(consumeInstallReferrerPlanCode()).resolves.toBeNull();
  expect(mockRequireOptional).not.toHaveBeenCalled();
});

it('survives a build without the native module', async () => {
  mockRequireOptional.mockReturnValue(null);

  await expect(consumeInstallReferrerPlanCode()).resolves.toBeNull();
});

it('treats a native failure as no referrer', async () => {
  getInstallReferrer.mockRejectedValue(new Error('service unavailable'));

  await expect(consumeInstallReferrerPlanCode()).resolves.toBeNull();
});

it('gives up after the timeout instead of blocking startup', async () => {
  jest.useFakeTimers();
  try {
    getInstallReferrer.mockReturnValue(new Promise(() => undefined));
    const pending = consumeInstallReferrerPlanCode();
    // Let the storage read settle before advancing time.
    await Promise.resolve();
    await Promise.resolve();
    jest.advanceTimersByTime(INSTALL_REFERRER_TIMEOUT_MS);

    await expect(pending).resolves.toBeNull();
  } finally {
    jest.useRealTimers();
  }
});

it('skips the referrer when the stored flag cannot be read', async () => {
  (SecureStore.getItemAsync as jest.Mock).mockRejectedValueOnce(new Error('decrypt failed'));

  await expect(consumeInstallReferrerPlanCode()).resolves.toBeNull();
  expect(getInstallReferrer).not.toHaveBeenCalled();
});
