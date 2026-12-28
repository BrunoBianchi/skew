-- Repetir o teste cria outro check, em vez de reabrir o que já foi concluído.
alter table github_checks
  add column closed boolean not null default false, -- check_run_id já está concluído no GitHub
  add column previous_id bigint not null default 0; -- o check que check_run_id substituiu
update github_checks set closed = true where check_run_id is not null and status = 'completed' and synced = revision;
