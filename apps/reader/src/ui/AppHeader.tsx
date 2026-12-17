import { Link, useRouter } from '../router';
import { useSession } from '../session';

/** Shared top bar. The brand is always a real list link (History API aware). */
export function AppHeader() {
  const { token, user, signOut } = useSession();
  const { navigate } = useRouter();

  return (
    <header className="app-header">
      <div className="app-header__inner">
        <Link to="/reader/" className="brand" aria-label="阅读画布首页">
          <span className="brand__mark" aria-hidden="true">
            R
          </span>
          <span className="brand__text">
            <span className="brand__name">阅读画布</span>
            <span className="brand__sub">Retain Reader</span>
          </span>
        </Link>
        {token ? (
          <div className="app-header__account">
            <span className="account-name" title="当前登录账号">
              {user?.nickname || user?.email || '已登录'}
            </span>
            <button
              type="button"
              className="button button--quiet button--small"
              onClick={() => {
                signOut();
                navigate('/reader/login', { replace: true });
              }}
            >
              退出登录
            </button>
          </div>
        ) : (
          <span className="app-header__hint">语法拆分 · 原文标注</span>
        )}
      </div>
    </header>
  );
}
