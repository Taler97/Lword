import type { TokenClaims, TokenVerifier } from '../../src/http/auth.js';
import { unauthorized } from '../../src/http/errors.js';

export const USER_TOKEN = 'test-user-token';
export const SERVICE_TOKEN = 'test-service-token';
export const NARROW_SERVICE_TOKEN = 'test-service-token-narrow';
export const EXPIRED_TOKEN = 'test-expired-token';

/**
 * 假验签器：把「token 字符串 → 声明」写死，契约测试不依赖 JWKS / 网络。
 * 真实实现（createJwksVerifier）负责 alg/kid/iss/aud/exp 校验，这里不重复。
 */
export function fakeVerifier(): TokenVerifier {
  const table = new Map<string, TokenClaims>([
    [USER_TOKEN, { sub: 'u_0001', token_use: 'user', scope: [] }],
    [SERVICE_TOKEN, { sub: 'srs-service', token_use: 'service', scope: ['word:internal:read'] }],
    [NARROW_SERVICE_TOKEN, { sub: 'read-service', token_use: 'service', scope: ['stats:read'] }],
  ]);
  return async (token: string) => {
    if (token === EXPIRED_TOKEN) {
      throw unauthorized('token expired');
    }
    const claims = table.get(token);
    if (!claims) {
      throw unauthorized('invalid token');
    }
    return claims;
  };
}

export function bearer(token: string): { authorization: string } {
  return { authorization: `Bearer ${token}` };
}
