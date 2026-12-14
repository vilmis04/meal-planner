-- Live updates of shopping lists (G6) without Supabase Realtime. Each change to a list's lines, their purchases (G7)
-- or the list row is recorded in a setting local to the transaction, in the shape Realtime sent it, and the app
-- (rls/rls.go, shoppinglive) reads the record before the transaction ends and sends it on the list's private channel
-- once committed. A rolled back transaction takes its record with it, so nothing is sent for it.
--
-- The record holds at most 200 changes (recorded_changes_limit), so a large write (a rebuilt list, a deleted plan) does not
-- grow it without bound. Past that, a list gets one "refresh" entry instead, and its page reads the list again.

create or replace function public.record_shopping_list_change(list_id uuid, event text, payload jsonb)
returns void
language plpgsql
set search_path = ''
as $$
declare
  recorded_changes_limit constant integer := 200;
  recorded jsonb := coalesce(nullif(current_setting('app.shopping_list_changes', true), ''), '[]')::jsonb;
  refresh jsonb := jsonb_build_object('list', list_id, 'event', 'refresh', 'payload', '{}'::jsonb);
begin
  if jsonb_array_length(recorded) < recorded_changes_limit then
    recorded := recorded || jsonb_build_array(jsonb_build_object('list', list_id, 'event', event, 'payload', payload));
  elsif not recorded @> jsonb_build_array(refresh) then
    recorded := recorded || jsonb_build_array(refresh);
  else
    return;
  end if;

  perform set_config('app.shopping_list_changes', recorded::text, true);
end;
$$;

comment on function public.record_shopping_list_change(uuid, text, jsonb) is
  'Adds a change of a shopping list to the transaction''s record (app.shopping_list_changes), which the app sends on '
  'the list''s channel once committed (G6).';

-- Only the triggers below may record a change: called through the data gateway's rpc, it would send anything to any
-- list's members.
revoke execute on function public.record_shopping_list_change(uuid, text, jsonb)
  from public, anon, authenticated, service_role;

-- The trigger functions run as their owner, as the people whose writes fire them may not call the function above.
create or replace function public.record_shopping_item_change()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
begin
  if tg_op = 'DELETE' then
    -- As Realtime sent a deleted row under row level security: its primary key only.
    perform public.record_shopping_list_change(
      old.list_id, 'item', jsonb_build_object('eventType', tg_op, 'old', jsonb_build_object('id', old.id))
    );
    return old;
  end if;

  perform public.record_shopping_list_change(
    new.list_id, 'item', jsonb_build_object('eventType', tg_op, 'new', to_jsonb(new))
  );
  return new;
end;
$$;

create or replace function public.record_purchase_change()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
begin
  if tg_op = 'DELETE' then
    perform public.record_shopping_list_change(
      old.list_id, 'purchase', jsonb_build_object('eventType', tg_op, 'old', jsonb_build_object('item_id', old.item_id))
    );
    return old;
  end if;

  perform public.record_shopping_list_change(
    new.list_id, 'purchase', jsonb_build_object('eventType', tg_op, 'new', to_jsonb(new))
  );
  return new;
end;
$$;

-- Only what the page reads of the list row (resources/js/utils/shoppingListLive.schema.ts).
create or replace function public.record_shopping_list_row_change()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
begin
  perform public.record_shopping_list_change(
    new.id,
    'list',
    jsonb_build_object(
      'eventType', tg_op,
      'new', jsonb_build_object(
        'id', new.id,
        'source_version', new.source_version,
        'generated_version', new.generated_version,
        'missing_swap_count', new.missing_swap_count
      )
    )
  );
  return new;
end;
$$;

drop trigger if exists shopping_items_record_change on public.shopping_items;
create trigger shopping_items_record_change
  after insert or update or delete on public.shopping_items
  for each row execute function public.record_shopping_item_change();

drop trigger if exists purchases_record_change on public.purchases;
create trigger purchases_record_change
  after insert or update or delete on public.purchases
  for each row execute function public.record_purchase_change();

drop trigger if exists shopping_lists_record_change on public.shopping_lists;
create trigger shopping_lists_record_change
  after update on public.shopping_lists
  for each row execute function public.record_shopping_list_row_change();
