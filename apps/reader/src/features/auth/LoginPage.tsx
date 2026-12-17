import { useEffect, useState, type FormEvent } from 'react';
import { apiFetch } from '../../api';
import { useRouter } from '../../router';
import { useSession } from '../../session';
import type { LoginData } from '../../types';

/** Only allow in-app absolute reader paths as the post-login destination. */
export function safeNext(search: string): string {
  const value = new URLSearchParams(search).get('next');
  if (
    value &&
    value.startsWith('/reader') &&
    !value.startsWith('//') &&
    !value.startsWith('/reader/login')
  ) {
    return value;
  }
  return '/reader/';
}

export function LoginPage() {
  const { token, signIn } = useSession();
  const { location, navigate } = useRouter();
  const next = safeNext(location.search);

  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (token) navigate(next, { replace: true });
  }, [token, next, navigate]);

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmedEmail = email.trim();
    if (!trimmedEmail || !password) {
      setError('请输入邮箱和密码。');
      return;
    }
    setSubmitting(true);
    setError(null);
    try {
      const data = await apiFetch<LoginData>('/auth/login', {
        method: 'POST',
        body: { email: trimmedEmail, password },
      });
      if (!data || typeof data.access_token !== 'string' || !data.access_token) {
        setError('登录响应缺少访问令牌，请稍后重试。');
        return;
      }
      signIn(data);
      navigate(next, { replace: true });
    } catch (caught) {
      setError(caught instanceof Error && caught.message ? caught.message : '登录失败，请稍后重试。');
    } finally {
      setSubmitting(false);
    }
  }

  if (token) {
    return (
      <div className="login-page">
        <section className="login-card" role="status">
          <p className="eyebrow">RETAIN READER</p>
          <h1>已登录</h1>
          <p className="muted">正在前往阅读界面…</p>
        </section>
      </div>
    );
  }

  return (
    <div className="login-page">
      <section className="login-card" aria-labelledby="login-title">
        <p className="eyebrow">RETAIN READER</p>
        <h1 id="login-title">登录阅读画布</h1>
        <p className="muted">
          使用 Retain 账号登录。访问令牌只保存在当前浏览器会话的 sessionStorage，不会写入构建产物。
        </p>
        <form className="form" onSubmit={onSubmit} noValidate>
          <div className="field">
            <label htmlFor="login-email">邮箱</label>
            <input
              id="login-email"
              name="email"
              type="email"
              autoComplete="username"
              value={email}
              onChange={(event) => setEmail(event.target.value)}
              placeholder="you@example.com"
              required
            />
          </div>
          <div className="field">
            <label htmlFor="login-password">密码</label>
            <input
              id="login-password"
              name="password"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              required
            />
          </div>
          {error && (
            <p className="form-error" role="alert" tabIndex={0}>
              {error}
            </p>
          )}
          <button type="submit" className="button button--primary button--block" disabled={submitting}>
            {submitting ? '登录中…' : '登录'}
          </button>
        </form>
        <p className="login-note">
          如果已有登录入口完成认证，可通过同一会话把令牌交接给本应用；本页面不读取任何构建时令牌。
        </p>
      </section>
    </div>
  );
}
