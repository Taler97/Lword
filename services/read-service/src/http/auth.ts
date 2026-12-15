import { createRemoteJWKSet, jwtVerify, type JWTPayload } from 'jose';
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

/** `u_00000042` / `42` → 42n；其它形态一律 400。 */
export function parseUserId(sub: string): bigint {
  const match = /^(?:u_)?(\d{1,19})$/.exec(sub.trim());
  if (!match) {
    throw unauthorized('token sub is not a user id');
  }
  return BigInt(match[1]);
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
 * JWT payload → 本服务声明。契约 §0.1 只有 user / service 两种值；
 * 少数字段（`access`）来自旧文档，按 user 处理避免上线即 401。
 */
export function toClaims(payload: JWTPayload): TokenClaims {
  const sub = typeof payload.sub === 'string' ? payload.sub : '';
  if (sub.length === 0) {
    throw unauthorized('token missing sub');
  }
  const rawUse = payload.token_use;
  const tokenUse: TokenUse | null =
    rawUse === 'service' ? 'service' : rawUse === 'user' || rawUse === 'access' ? 'user' : null;
  if (tokenUse === null) {
    throw unauthorized('token_use must be user or service');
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
      });
      return toClaims(payload);
    } catch (err) {
      if (err instanceof AppError) {
        throw err;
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
