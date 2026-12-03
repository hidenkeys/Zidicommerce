import test from 'node:test';
import assert from 'node:assert/strict';
import { assertContrast, checkContrast, contrast, parseThemes } from '../../../scripts/check-contrast.mjs';

test('semantic foregrounds and essential boundaries pass contrast in both themes', () => {
  const rows = checkContrast();
  assert.ok(rows.length >= 18);
  assertContrast(rows);
});
test('contrast calculation uses WCAG relative luminance and rejects failing pairs', () => {
  assert.equal(contrast('#000000', '#FFFFFF'), 21);
  assert.throws(() => assertContrast([{ pair: 'bad', light: 1, dark: 7, minimum: 4.5 }]), /light bad/);
});
test('theme parser inherits root values and resolves dark overrides', () => {
  const themes = parseThemes(':root { --z-ink: #111111; --z-brand: #FFC51A; } .dark { --z-ink: #EEEEEE; }');
  assert.equal(themes.dark['--z-brand'], '#FFC51A');
  assert.equal(themes.dark['--z-ink'], '#EEEEEE');
});
