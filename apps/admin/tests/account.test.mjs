import test from 'node:test';
import assert from 'node:assert/strict';
import { accountInitials, catalogueCount } from '../src/lib/account.ts';
test('account initials use names then email, never role', () => {
  assert.equal(accountInitials({ first_name: ' Ada ', last_name: 'Okoro', email: 'other@test' }), 'AO');
  assert.equal(accountInitials({ first_name: 'Ada' }), 'A');
  assert.equal(accountInitials({ last_name: 'Okoro' }), 'O');
  assert.equal(accountInitials({ first_name: ' ', email: 'v@test' }), 'V');
  assert.equal(accountInitials({ role: 'viewer' }), '?');
});
test('catalogue counts pluralise zero, one and many', () => {
  for (const [plural, singular] of [['categories', 'category'], ['products', 'product'], ['variants', 'variant']]) {
    assert.equal(catalogueCount(0, plural), `0 ${plural}`);
    assert.equal(catalogueCount(1, plural), `1 ${singular}`);
    assert.equal(catalogueCount(2, plural), `2 ${plural}`);
  }
});
