import { createRemoteJWKSet, errors as joseErrors, jwtVerify, type JWTPayload } from 'jose';
import type { FastifyRequest, preHandlerAsyncHookHandler } from 'fastify';
import { AppError, Codes, forbidden, unauthorized } from './errors.js';

export type TokenUse = 'user' | 'service';

export type TokenClaims = {
  sub: string;
  token_use: TokenUse;
  scope: string[];
  /** 库内用户 id；service token 没有。 */
  userId: bigint | null;
};

export type TokenVerifier = (token: string) => Promise<TokenClaims>;

declare module 'fastify' {
  interface FastifyRequest {
    claims?: TokenClaims;
  }
}

/** auth-service 的 access token `sub` 是正int64的十进制字符串；其它形态一律 401。 */
export function parseUserId(sub: string): bigint {
  const match = /^(\d{1,19})$/.exec(sub);
  if (!match) {
    throw unauthorized('token sub is not a user id');
  }
  const value = BigInt(match[1]);
  if (value <= 0n || value > 9223372036854775807n) {
    throw unauthorized('token sub is not a user id');
  }
  return value;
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

/** JWT payload → 本服务声明。契约 §0.1 只有 user / service 两种值。 */
export function toClaims(payload: JWTPayload): TokenClaims {
  const sub = typeof payload.sub === 'string' ? payload.sub : '';
  if (sub.length === 0) {
    throw unauthorized('token missing sub');
  }
  const rawUse = payload.token_use;
  const tokenUse: TokenUse | null = rawUse === 'service' ? 'service' : rawUse === 'user' ? 'user' : null;
  if (tokenUse === null) {
    throw unauthorized('token_use must be user or service');
  }
  if (tokenUse === 'service' && !sub.startsWith('svc:')) {
    throw unauthorized('service token sub must start with svc:');
  }
  const rawScope = payload.scope;
  const scope = Array.isArray(rawScope)
    ? rawScope.filter((item): item is string => typeof item === 'string')
    : typeof rawScope === 'string'
      ? rawScope.split(/\s+/).filter((item) => item.length > 0)
      : [];
  return { sub, token_use: tokenUse, scope, userId: tokenUse === 'user' ? parseUserId(sub) : null };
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
  /** 前端 access token：`token_use=user`，`sub` 必须是用户 id。 */
  user: preHandlerAsyncHookHandler;
};

export function authHooks(verifier: TokenVerifier): AuthHooks {
  const user: preHandlerAsyncHookHandler = async (request: FastifyRequest) => {
    const claims = await verifier(bearerToken(request.headers.authorization));
    if (claims.token_use !== 'user') {
      throw forbidden('user token required');
    }
    request.claims = claims;
  };

  return { user };
}

/** 取当前请求的用户 id；hook 已保证存在，这里只是收窄类型。 */
export function requireUserId(request: FastifyRequest): bigint {
  const id = request.claims?.userId;
  if (id === null || id === undefined) {
    throw new AppError(401, Codes.UNAUTHORIZED, 'user identity missing');
  }
  return id;
}
