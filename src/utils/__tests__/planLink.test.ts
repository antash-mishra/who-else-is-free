import { parseInstallReferrerPlanCode, parsePlanLinkText, parsePlanLinkUrl } from '@utils/planLink';

describe('parsePlanLinkUrl', () => {
  it.each([
    ['https://weifapp.com/p/x7Kq2m', 'x7Kq2m'],
    ['https://weifapp.com/p/x7Kq2m/sunday-walk-and-talk', 'x7Kq2m'],
    ['https://weifapp.com/p/x7Kq2m/', 'x7Kq2m'],
    ['https://weifapp.com/p/x7Kq2m/sunday-walk-and-talk/', 'x7Kq2m'],
    ['https://weifapp.com/p/x7Kq2m?utm_source=whatsapp', 'x7Kq2m'],
    ['https://weifapp.com/p/x7Kq2m/sunday-walk?ref=share#top', 'x7Kq2m'],
    ['https://www.weifapp.com/p/x7Kq2m', 'x7Kq2m'],
    ['HTTPS://WEIFAPP.COM/p/x7Kq2m', 'x7Kq2m'],
    ['https://weifapp.com:443/p/x7Kq2m', 'x7Kq2m'],
    ['weif://p/x7Kq2m', 'x7Kq2m'],
    ['weif://p/x7Kq2m/sunday-walk', 'x7Kq2m'],
    ['weif:///p/x7Kq2m', 'x7Kq2m'],
    ['  https://weifapp.com/p/x7Kq2m  ', 'x7Kq2m'],
  ])('reads the share code from %s', (url, code) => {
    expect(parsePlanLinkUrl(url)).toBe(code);
  });

  it.each([
    [null],
    [undefined],
    [''],
    ['not a url'],
    ['https://example.com/p/x7Kq2m'],
    ['https://weifapp.com.evil.com/p/x7Kq2m'],
    ['https://user@weifapp.com/p/x7Kq2m'],
    ['https://weifapp.com:8443/p/x7Kq2m'],
    ['http://weifapp.com/p/x7Kq2m'],
    ['https://weifapp.com/'],
    ['https://weifapp.com/p/'],
    ['https://weifapp.com/privacy'],
    ['https://weifapp.com/x/x7Kq2m'],
    ['https://weifapp.com/p/x7Kq2m/slug/extra'],
    ['https://weifapp.com/p/a b'],
    ['https://weifapp.com/p/%E0%A4%A'],
    ['https://weifapp.com/p/ab'],
    ['other://p/x7Kq2m'],
    ['exp+who-else-is-free://expo-development-client/?url=http%3A%2F%2F10.0.2.2%3A8081'],
  ])('ignores %s', (url) => {
    expect(parsePlanLinkUrl(url)).toBeNull();
  });
});

describe('parseInstallReferrerPlanCode', () => {
  it.each([
    ['plan=x7Kq2m', 'x7Kq2m'],
    ['plan%3Dx7Kq2m', 'x7Kq2m'],
    ['plan%253Dx7Kq2m', 'x7Kq2m'],
    ['utm_source=weifapp&plan=x7Kq2m', 'x7Kq2m'],
    ['utm_source%3Dweifapp%26plan%3Dx7Kq2m%26utm_medium%3Dweb', 'x7Kq2m'],
  ])('reads the plan code from %s', (referrer, code) => {
    expect(parseInstallReferrerPlanCode(referrer)).toBe(code);
  });

  it.each([
    [null],
    [''],
    ['utm_source=google-play&utm_medium=organic'],
    ['plan='],
    ['plan=a b'],
    ['notplan=x7Kq2m'],
    ['%E0%A4%A'],
  ])('ignores %s', (referrer) => {
    expect(parseInstallReferrerPlanCode(referrer)).toBeNull();
  });
});

describe('parsePlanLinkText', () => {
  it.each([
    ['https://weifapp.com/p/x7Kq2m/friday-hike', 'x7Kq2m'],
    ['  https://weifapp.com/p/x7Kq2m\n', 'x7Kq2m'],
    ['Join my plan on weif: https://weifapp.com/p/x7Kq2m', 'x7Kq2m'],
  ])('reads the share code from %j', (text, code) => {
    expect(parsePlanLinkText(text)).toBe(code);
  });

  it.each([null, '', 'hello there', 'https://example.com/p/x7Kq2m', 'weifapp.com/p/x7Kq2m'])(
    'ignores %j',
    (text) => {
      expect(parsePlanLinkText(text)).toBeNull();
    },
  );
});
