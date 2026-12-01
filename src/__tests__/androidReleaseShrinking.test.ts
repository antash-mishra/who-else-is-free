/**
 * Guards R8 in Android release builds (from 1.1.0). Play flagged 1.0.0's code
 * as unoptimized. The keep rules stop a crash the R8 build hit when a stack
 * screen opened from a tab (expo-blur fell back to a destroyed RenderScript
 * context). These settings only reach the app through a native build, so a
 * regression here would ship silently.
 */
const appConfig = jest.requireActual('../../app.config.js').default;

const buildProperties = () => {
  const entry = appConfig.expo.plugins.find(
    (plugin: unknown) => Array.isArray(plugin) && plugin[0] === 'expo-build-properties',
  );
  return entry?.[1]?.android;
};

describe('android release shrinking', () => {
  it('runs R8 on release builds', () => {
    expect(buildProperties()?.enableMinifyInReleaseBuilds).toBe(true);
  });

  it('leaves resource shrinking off', () => {
    expect(buildProperties()?.enableShrinkResourcesInReleaseBuilds).toBeFalsy();
  });

  it('keeps the classes whose absence crashed the R8 build', () => {
    const rules: string = buildProperties()?.extraProguardRules ?? '';
    expect(rules.split('\n')).toEqual(
      expect.arrayContaining([
        '-keep class eightbitlab.com.blurview.** { *; }',
        '-keep class expo.modules.blur.** { *; }',
        '-keep class com.swmansion.rnscreens.** { *; }',
        '-keep class com.facebook.react.views.view.** { *; }',
      ]),
    );
  });
});
