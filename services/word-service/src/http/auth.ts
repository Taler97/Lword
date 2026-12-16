import { createRemoteJWKSet, errors as joseErrors, jwtVerify, type JWTPayload } from 'jose';
import type { FastifyRequest, preHandlerAsyncHookHandler } from 'fastify';
import { Codes, AppError, forbidden, unauthorized } from './errors.js';

export type TokenUse = 'user' | 'service';

export type TokenClaims = {
  sub: string;
  token_use: TokenUse;
  scope: string[];
};

export type TokenVerifier = (token: string) => Promise<TokenClaims>;

declare module 'fastify' {
  interface FastifyRequest {
    claims?: TokenClaims;
  }
}

/** 从 Authorization 头取 Bearer token；缺失或格式错一律 401/20001。 */
export function bearerToken(header: string | undefined): string {
  if (!header) {
    throw unauthorized('missing authorization header');
  }
  const [scheme, ...rest] = header.trim().split(/\s+/);
  const token = rest.join('');
  if (scheme?.toLowerCase() !== 'bearer' || token.length === 0) {
    throw unauthorized('malformed authorization header');
  }
  return token;
}

/**
 * 把 JWT payload 折算成本服务的声明。
 * 缺 exp/iss/aud/kid 的校验由 jose 的 jwtVerify 负责；这里只管业务口径：
 * sub 必填、token_use 只能是 user|service。
 */
export function toClaims(payload: JWTPayload): TokenClaims {
  const sub = typeof payload.sub === 'string' ? payload.sub : '';
  if (sub.length === 0) {
    throw unauthorized('token missing sub');
  }
  const use = payload.token_use;
  if (use !== 'user' && use !== 'service') {
    throw unauthorized('token_use must be user or service');
  }
  const rawScope = payload.scope;
  const scope = Array.isArray(rawScope)
    ? rawScope.filter((item): item is string => typeof item === 'string')
    : typeof rawScope === 'string'
      ? rawScope.split(/\s+/).filter((item) => item.length > 0)
      : [];
  return { sub, token_use: use, scope };
}

/** JWKS 远程校验：auth-service 的 /auth/.well-known/jwks.json，自带 kid 轮转缓存。 */
export function createJwksVerifier(opts: { jwksUrl: string; issuer: string; audience: string }): TokenVerifier {
  const jwks = createRemoteJWKSet(new URL(opts.jwksUrl));
  return async (token) => {
    try {
      const { payload } = await jwtVerify(token, jwks, {
        issuer: opts.issuer,
        audience: opts.audience,
        algorithms: ['EdDSA'],
        requiredClaims: ['exp', 'iat', 'sub', 'jti', 'token_use'],
      });
      return toClaims(payload);
    } catch (err) {
      if (err instanceof AppError) {
        throw err;
      }
      if (err instanceof joseErrors.JWTExpired) {
        throw new AppError(401, Codes.TOKEN_EXPIRED, 'access token expired');
      }
      throw unauthorized('invalid token');
    }
  };
}

export type AuthHooks = {
  user: preHandlerAsyncHookHandler;
  service: (scope: string) => preHandlerAsyncHookHandler;
};

/**
 * user token 只能打 /words/{id} 与 /words/search；
 * service token 必须带 word:internal:read 才能打 /words/internal/*；
 * 两边互不通用（02 §0.1）。
 */
export function authHooks(verifier: TokenVerifier): AuthHooks {
  const verify = async (request: FastifyRequest): Promise<TokenClaims> => {
    const claims = await verifier(bearerToken(request.headers.authorization));
    request.claims = claims;
    return claims;
  };

  const user: preHandlerAsyncHookHandler = async (request) => {
    const claims = await verify(request);
    if (claims.token_use !== 'user') {
      throw forbidden('user token required');
    }
  };

  const service = (scope: string): preHandlerAsyncHookHandler => async (request) => {
    const claims = await verify(request);
    if (claims.token_use !== 'service') {
      throw forbidden('service token required');
    }
    if (!claims.scope.includes(scope)) {
      throw new AppError(403, Codes.FORBIDDEN, `missing scope ${scope}`);
    }
  };

  return { user, service };
}
