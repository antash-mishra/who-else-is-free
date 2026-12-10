/**
 * Guards the native link setup that lets shared plan links
 * (https://weifapp.com/p/{code}) open the app. These settings only reach users
 * through a new store build, so a regression here would ship silently.
 */
const appConfig = jest.requireActual('../../app.config.js').default;

describe('plan link config', () => {
  it('registers the weif URL scheme', () => {
    expect(appConfig.expo.scheme).toBe('weif');
  });

  it('associates weifapp.com for iOS universal links', () => {
    expect(appConfig.expo.ios.associatedDomains).toEqual(['applinks:weifapp.com']);
  });

  it('declares a verified Android app link for weifapp.com/p/', () => {
    expect(appConfig.expo.android.intentFilters).toEqual([
      {
        action: 'VIEW',
        autoVerify: true,
        data: [{ scheme: 'https', host: 'weifapp.com', pathPrefix: '/p/' }],
        category: ['BROWSABLE', 'DEFAULT'],
      },
    ]);
  });

  it('keeps the existing permission guards', () => {
    expect(appConfig.expo.android.blockedPermissions).toEqual(
      expect.arrayContaining([
        'com.google.android.gms.permission.AD_ID',
        'android.permission.CAMERA',
      ]),
    );
  });
});
