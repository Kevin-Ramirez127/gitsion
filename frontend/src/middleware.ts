import { defineMiddleware } from 'astro:middleware';
import {
  ADMIN_COOKIE,
  verifyAdminSessionCookie,
  writesEnabled,
} from './lib/auth';

const PAGE_CACHE_SECONDS = 30;

interface EdgeCaches {
  default?: Cache;
}

function edgeCache(): Cache | null {
  const store = (globalThis as unknown as { caches?: EdgeCaches }).caches;
  return store?.default ?? null;
}

function cacheablePath(pathname: string): boolean {
  return (
    pathname === '/' ||
    pathname === '/issues' ||
    pathname === '/pulls' ||
    pathname.startsWith('/repos/')
  );
}

/**
 * Expose session state to pages and harden every response. Administrative
 * handlers enforce authorization themselves, independently of the URL spelling.
 */
export const onRequest = defineMiddleware(async (context, next) => {
  const path = context.url.pathname;
  const cache = edgeCache();
  const adminCookie = context.cookies.get(ADMIN_COOKIE)?.value;
  const theme = context.cookies.get('gitsion_theme')?.value === 'light' ? 'light' : 'dark';
  // Only clean public pages are cached. Filtered/search URLs stay dynamic so
  // arbitrary query strings cannot create unbounded cache entries.
  const cacheable =
    cache !== null &&
    context.request.method === 'GET' &&
    context.url.search === '' &&
    !adminCookie &&
    cacheablePath(path);
  let cacheKey: Request | null = null;
  if (cacheable) {
    const keyURL = new URL(context.url);
    if (theme === 'light') keyURL.searchParams.set('__theme', 'light');
    cacheKey = new Request(keyURL, { method: 'GET' });
    const hit = await cache.match(cacheKey);
    if (hit) return harden(new Response(hit.body, hit), path);
  }

  context.locals.isAdmin = verifyAdminSessionCookie(
    adminCookie,
  );
  context.locals.writesEnabled = writesEnabled();

  const response = harden(await next(), path);
  if (
    cache !== null &&
    cacheKey !== null &&
    response.status === 200 &&
    (response.headers.get('content-type') ?? '').includes('text/html')
  ) {
    const headers = new Headers(response.headers);
    headers.set('Cache-Control', `public, max-age=${PAGE_CACHE_SECONDS}`);
    const copy = new Response(response.clone().body, { status: 200, headers });
    try {
      await cache.put(cacheKey, copy);
    } catch {
      // Cache API is best-effort; never fail a public page because of it.
    }
  }
  return response;
});

function harden(response: Response, path: string): Response {
  response.headers.set('X-Content-Type-Options', 'nosniff');
  response.headers.set('X-Frame-Options', 'DENY');
  response.headers.set('Referrer-Policy', 'no-referrer');
  response.headers.set('Permissions-Policy', 'camera=(), microphone=(), geolocation=()');
  response.headers.set(
    'Content-Security-Policy',
    [
      "default-src 'self'",
      "img-src 'self' data: https://github.com https://avatars.githubusercontent.com https://*.githubusercontent.com",
      "style-src 'self' 'unsafe-inline'",
      "script-src 'self' 'unsafe-inline'",
      "connect-src 'self' ws: wss:",
      "font-src 'self'",
      "base-uri 'self'",
      "form-action 'self'",
      "frame-ancestors 'none'",
    ].join('; '),
  );

  if (path === '/admin' || path.startsWith('/admin/')) {
    response.headers.set('X-Robots-Tag', 'noindex, nofollow');
  }

  if (response.headers.get('content-type')?.includes('text/html')) {
    response.headers.set('Cache-Control', 'no-store');
  }

  return response;
}
