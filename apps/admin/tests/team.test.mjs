import test from 'node:test';
import assert from 'node:assert/strict';
import { memberLockReason } from '../src/lib/team.ts';
test('own row and owner row are locked; others are editable', () => {
  assert.equal(memberLockReason({ user_id: 'u1', is_owner: false }, 'u1'), 'You');
  assert.equal(memberLockReason({ user_id: 'u1', is_owner: true }, 'u1'), 'You');
  assert.equal(memberLockReason({ user_id: 'u2', is_owner: true }, 'u1'), 'Owner');
  assert.equal(memberLockReason({ user_id: 'u2', is_owner: false }, 'u1'), '');
  assert.equal(memberLockReason({ user_id: '', is_owner: false }, ''), '');
});
