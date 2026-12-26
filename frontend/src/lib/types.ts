export interface User {
  login: string;
  avatarUrl: string;
  htmlUrl: string;
}

export interface Owner {
  login: string;
  type: string;
  avatarUrl: string;
  htmlUrl: string;
}

export interface PullRequest {
  number: number;
  title: string;
  state: 'open' | 'merged' | 'closed' | string;
  draft: boolean;
  author: User;
  htmlUrl: string;
  headRef?: string;
  baseRef?: string;
  createdAt: string;
  updatedAt: string;
  mergedAt?: string | null;
  mergeCommitSha?: string;
  mergedBy?: User | null;
  closedAt?: string | null;
}

export interface Tag {
  name: string;
  commitSha: string;
}

export interface Issue {
  number: number;
  title: string;
  state: 'open' | 'closed' | string;
  author: User;
  labels: string[];
  comments: number;
  htmlUrl: string;
  createdAt: string;
  updatedAt: string;
  closedAt?: string | null;
}

export interface Push {
  id: number;
  actor: User;
  ref: string;
  before: string;
  after: string;
  timestamp: string;
  forced: boolean;
}

export interface Repository {
  fullName: string;
  name: string;
  owner: Owner;
  description: string;
  htmlUrl: string;
  language: string;
  defaultBranch: string;
  visibility: string;
  topics: string[];
  stars: number;
  forks: number;
  openItems: number;
  pushedAt: string;
  /** Older snapshots have no attributed push history until their next sync. */
  pushes?: Push[];
  latestPr: PullRequest | null;
  pullRequests?: PullRequest[];
  tags: Tag[];
  issues: Issue[];
  contributors: User[];
  trackedAt: string;
  lastSyncedAt: string;
  lastSyncAttempt: string;
  syncError?: string;
}

export interface OwnerSummary {
  login: string;
  type: string;
  avatarUrl: string;
  htmlUrl: string;
  repoCount: number;
}

/** The repository fields embedded in feed, issue and pull request payloads. */
export type RepositoryRef = Pick<Repository, 'fullName' | 'name' | 'owner'>;
