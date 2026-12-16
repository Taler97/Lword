import { describe, expect, it } from 'vitest';
import { parseUserId, toClaims } from '../../src/http/auth.js';

describe('read-service JWT claims', () => {
  it('只接受 auth-service 的数值 sub（正 int64）', () => {
    expect(parseUserId('42')).toBe(42n);
    expect(parseUserId('9223372036854775807')).toBe(9223372036854775807n);
    expect(() => parseUserId('u_00000042')).toThrow();
    expect(() => parseUserId('0')).toThrow();
    expect(() => parseUserId('9223372036854775808')).toThrow();
    expect(() => parseUserId(' 42 ')).toThrow();
  });

  it('user token 只能 token_use=user；旧 access 值拒绝', () => {
    expect(() => toClaims({ sub: '42', token_use: 'access' })).toThrow();
    expect(toClaims({ sub: '42', token_use: 'user', scope: 'a b' })).toMatchObject({
      token_use: 'user', userId: 42n, scope: ['a', 'b'],
    });
    expect(() => toClaims({ sub: 'not-a-number', token_use: 'user' })).toThrow();
  });

  it('service token 保留服务身份、无 userId，scope 按空格切分', () => {
    const claims = toClaims({
      sub: 'svc:read-service', token_use: 'service', scope: 'word:internal:read srs:states:read',
    });
    expect(claims).toMatchObject({ token_use: 'service', userId: null });
    expect(claims.scope).toEqual(['word:internal:read', 'srs:states:read']);
    expect(() => toClaims({ sub: 'read-service', token_use: 'service' })).toThrow();
  });
});
