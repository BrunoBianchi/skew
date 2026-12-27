create table orgs (
  id bigint generated always as identity primary key,
  name text not null unique,
  created_at timestamptz not null default now()
);

create table tokens (
  id bigint generated always as identity primary key,
  org_id bigint not null references orgs on delete cascade,
  name text not null,
  role text not null check (role in ('read', 'write', 'admin')),
  hash bytea not null unique, -- o token em si nunca é guardado
  created_at timestamptz not null default now(),
  last_used_at timestamptz,
  revoked_at timestamptz
);

create table releases (
  id uuid primary key default gen_random_uuid(),
  org_id bigint not null references orgs on delete cascade,
  digest bytea not null, -- SHA-256 do relatório: enviar o mesmo de novo não duplica
  report bytea not null, -- o report.json, tal como recebido
  project text not null,
  verdict text not null,
  approved boolean not null,
  partial boolean not null,
  note text not null,
  a jsonb not null,
  b jsonb not null,
  a_id text not null,
  b_id text not null,
  scenarios_passed int not null,
  scenarios_total int not null,
  repository text not null,
  branch text not null,
  commit text not null,
  pull_request int not null,
  run_url text not null,
  started_at timestamptz not null,
  duration_ms bigint not null,
  received_at timestamptz not null default now(),
  unique (org_id, digest)
);
create index on releases (org_id, started_at desc, id);
create index on releases (org_id, project, started_at desc);
create index on releases (org_id, project, b_id);
create index on releases (org_id, project, commit);
create index on releases (received_at);

create table scenarios (
  release_id uuid not null references releases on delete cascade,
  id text not null,
  verdict text not null,
  primary key (release_id, id)
);

create table evidence (
  release_id uuid not null references releases on delete cascade,
  path text not null,
  size bigint, -- nulo enquanto o arquivo não chega
  primary key (release_id, path)
);

create table runs (
  id uuid primary key default gen_random_uuid(),
  org_id bigint not null references orgs on delete cascade,
  project text not null,
  a text not null,
  b text not null,
  profile text not null,
  scenario text not null,
  status text not null default 'queued' check (status in ('queued', 'running', 'done', 'failed', 'canceled')),
  error text not null default '',
  release_id uuid references releases on delete set null,
  commit text not null default '', -- preenchido quando a execução foi pedida pelo check do GitHub
  pull_request int not null default 0,
  cancel_requested boolean not null default false,
  created_at timestamptz not null default now(),
  started_at timestamptz,
  heartbeat_at timestamptz,
  finished_at timestamptz
);
create index on runs (created_at) where status = 'queued';
create index on runs (org_id, created_at desc);

create table github_repositories (
  id bigint primary key, -- o identificador do GitHub, que não muda quando o repositório é renomeado
  full_name text not null,
  installation_id bigint not null,
  org_id bigint not null references orgs on delete cascade,
  project text not null,
  active boolean not null default true,
  unique (org_id, project)
);

create table github_deliveries (
  id text primary key,
  received_at timestamptz not null default now()
);

-- O que o check de cada commit deve mostrar. Quem escreve aqui não fala com o GitHub; quem fala é o
-- sincronizador, que compara revision com synced.
create table github_checks (
  repository_id bigint not null references github_repositories on delete cascade,
  sha text not null,
  check_run_id bigint,
  status text not null check (status in ('queued', 'in_progress', 'completed')),
  conclusion text not null default '',
  title text not null,
  summary text not null,
  details_url text not null default '',
  started_at timestamptz not null default '-infinity', -- início do teste que produziu este estado
  revision bigint not null default 1,
  synced bigint not null default 0,
  attempts int not null default 0,
  next_attempt_at timestamptz not null default now(),
  last_error text not null default '',
  primary key (repository_id, sha)
);
create index on github_checks (next_attempt_at) where synced < revision;
