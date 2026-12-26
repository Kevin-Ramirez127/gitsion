import type { Activity, ActivityKind } from './activity';
import type {
  IssueEntry,
  IssueState,
  PullRequestEntry,
  TagCount,
} from './collections';
import type { OwnerSummary, Repository } from './types';

const baseURL = (
  process.env.BACKEND_URL ||
  (import.meta.env.BACKEND_URL as string | undefined) ||
  'http://localhost:8080'
).replace(/\/+$/, '');

export class ApiError extends Error {
  status: number;
  code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  let response: Response;
  try {
    response = await fetch(baseURL + path, {
      ...init,
      headers: {
        Accept: 'application/json',
        ...(init.body ? { 'Content-Type': 'application/json' } : {}),
        ...init.headers,
      },
      signal: AbortSignal.timeout(30_000),
    });
  } catch {
    throw new ApiError(
      0,
      'network_error',
      'Could not load the feed. Try again shortly.',
    );
  }

  if (response.status === 204) {
    return undefined as T;
  }

  const text = await response.text();
  let payload: unknown = null;
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      payload = null;
    }
  }

  if (!response.ok) {
    const envelope = payload as { error?: { code?: string; message?: string } } | null;
    throw new ApiError(
      response.status,
      envelope?.error?.code ?? 'unknown_error',
      envelope?.error?.message ?? `Request failed with status ${response.status}`,
    );
  }

  return payload as T;
}

export async function listRepositories(owner?: string): Promise<Repository[]> {
  const query = owner ? `?owner=${encodeURIComponent(owner)}` : '';
  const data = await request<{ repositories: Repository[] }>(`/api/v1/repos${query}`);
  return data.repositories ?? [];
}

export async function getRepository(owner: string, name: string): Promise<Repository> {
  return request<Repository>(
    `/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(name)}`,
  );
}

export async function listOwners(): Promise<OwnerSummary[]> {
  const data = await request<{ owners: OwnerSummary[] }>('/api/v1/owners');
  return data.owners ?? [];
}

export interface SitemapRepository {
  owner: string;
  name: string;
  pushedAt: string;
  issuesUpdatedAt: string;
  pullsUpdatedAt: string;
}

/** Loads compact repository metadata for sitemap generation. */
export async function listSitemap(): Promise<SitemapRepository[]> {
  const data = await request<{ repositories: SitemapRepository[] }>('/api/v1/sitemap');
  return data.repositories ?? [];
}

export interface FeedApiResult {
  activities: Activity[];
  filteredCount: number;
  allActivityCount: number;
  kindCounts: Record<ActivityKind, number>;
  labels: Array<{ label: string; count: number }>;
  owners: OwnerSummary[];
  totalRepos: number;
  ownerRepos: number;
  matchedRepos: number;
  searchedRepos: number;
  openIssues: number;
  reposWithOpenPR: number;
  lastSync: string;
  selectedKinds: ActivityKind[];
  selectedLabels: string[];
  ranking: Array<{ fullName: string; count: number }>;
  selectedRepository: string;
  page: number;
  pageCount: number;
  latest: string;
}

/** Loads the already-filtered dashboard feed and its aggregate counts. */
export async function getFeed(params: URLSearchParams): Promise<FeedApiResult> {
  const query = params.toString();
  return request<FeedApiResult>(`/api/v1/feed${query ? `?${query}` : ''}`);
}

export interface IssuesApiResult {
  open: IssueEntry[];
  closed: IssueEntry[];
  openCount: number;
  closedCount: number;
  openPage: number;
  closedPage: number;
  openPageCount: number;
  closedPageCount: number;
  allStateCounts: Record<IssueState, number>;
  stateCounts: Record<IssueState, number>;
  tagCounts: TagCount[];
  allIssueCount: number;
  filteredCount: number;
  stateScopedCount: number;
  selectedTags: string[];
  selectedStates: IssueState[];
  totalRepos: number;
}

/** Loads one filtered and paginated issues page from the backend. */
export async function getIssues(params: URLSearchParams): Promise<IssuesApiResult> {
  const query = params.toString();
  return request<IssuesApiResult>(`/api/v1/issues${query ? `?${query}` : ''}`);
}

export interface PullsApiResult {
  open: PullRequestEntry[];
  closed: PullRequestEntry[];
  openCount: number;
  closedCount: number;
  openPage: number;
  closedPage: number;
  openPageCount: number;
  closedPageCount: number;
  allPullCount: number;
  totalRepos: number;
}

/** Loads one paginated pull request page from the backend. */
export async function getPulls(params: URLSearchParams): Promise<PullsApiResult> {
  const query = params.toString();
  return request<PullsApiResult>(`/api/v1/pulls${query ? `?${query}` : ''}`);
}

export async function trackRepository(repository: string): Promise<Repository> {
  return request<Repository>('/api/v1/repos', {
    method: 'POST',
    headers: adminHeaders(),
    body: JSON.stringify({ repository }),
  });
}

export async function untrackRepository(owner: string, name: string): Promise<void> {
  await request<void>(
    `/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(name)}`,
    { method: 'DELETE', headers: adminHeaders() },
  );
}

export async function refreshRepository(owner: string, name: string): Promise<Repository> {
  return request<Repository>(
    `/api/v1/repos/${encodeURIComponent(owner)}/${encodeURIComponent(name)}/refresh`,
    { method: 'POST', headers: adminHeaders() },
  );
}

export async function syncAll(): Promise<void> {
  await request<{ status: string }>('/api/v1/sync', {
    method: 'POST',
    headers: adminHeaders(),
  });
}

/** Checks a candidate token against the backend without creating a session. */
export async function verifyAdminSession(token: string): Promise<void> {
  await request<void>('/api/v1/admin/session', {
    headers: { Authorization: `Bearer ${token}` },
  });
}

function adminHeaders(): Record<string, string> {
  const token = (process.env.ADMIN_TOKEN ?? '').trim();
  return token ? { Authorization: `Bearer ${token}` } : {};
}

/** Turns an unknown thrown value into a message safe to show in a flash. */
export function errorMessage(error: unknown, fallback = 'Something went wrong.'): string {
  if (error instanceof ApiError) return error.message;
  if (error instanceof Error && error.message) return error.message;
  return fallback;
}
