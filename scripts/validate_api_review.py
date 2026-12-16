#!/usr/bin/env python3
"""Independently verify the complete before/after audit and immutable assets."""
from __future__ import annotations

import json
import hashlib
import re
import subprocess
from datetime import datetime
from pathlib import Path
from zoneinfo import ZoneInfo

from skill_validation_config import PAYMENT_SOURCE_LOCK, ONBOARDING_SOURCE_LOCK, USER_ONBOARDING_SOURCE_LOCK, ONBOARDING_EXTENSION_SOURCE_LOCK
from validation_runtime import require_assertions_enabled

require_assertions_enabled()
ROOT = Path(__file__).resolve().parent.parent
REPORT = ROOT / 'maintainer-contracts/api-review-2026-10-08.json'
CATALOGS = {
    'payment': 'huifu-pay-integration/references/payment-complete-field-catalog.md',
    'merchant': 'huifu-merchant-onboarding/references/merchant-onboarding-complete-field-catalog.md',
    'user': 'huifu-merchant-onboarding/references/user-onboarding-complete-field-catalog.md',
    'extension': 'huifu-merchant-onboarding/references/onboarding-extension-complete-field-catalog.md',
}
PAYMENT = 'huifu-pay-integration'
ONBOARDING = 'huifu-merchant-onboarding'


def git_bytes(commit: str, path: str) -> bytes:
    assert re.fullmatch(r'[0-9a-f]{40}', commit), commit
    return subprocess.check_output(['git', 'show', f'{commit}:{path}'], cwd=ROOT)


def records(text: str) -> dict:
    result = {}
    title = ''
    for line in text.splitlines():
        if line.startswith('## '):
            title = line[3:]
        if not line.startswith('| `'):
            continue
        cells = [cell.strip().replace('\\|', '|') for cell in re.split(r'(?<!\\)\|', line.strip().strip('|'))]
        assert len(cells) in (6, 9)
        key = title, cells[0].strip('`')
        assert key not in result
        columns = ['wire','decoded','name','type','length','required','status','description'] if len(cells) == 9 else ['name','type','length','required','description']
        result[key] = dict(zip(columns, cells[1:]))
    return result


def comparison(before: dict, after: dict) -> dict:
    return {
        'before': len(before), 'after': len(after),
        'added': [{'interface': k[0], 'path': k[1], 'after': after[k]} for k in sorted(after.keys()-before.keys())],
        'removed': [{'interface': k[0], 'path': k[1], 'before': before[k]} for k in sorted(before.keys()-after.keys())],
        'changed': [{'interface': k[0], 'path': k[1], 'before': before[k], 'after': after[k]} for k in sorted(after.keys() & before.keys()) if after[k] != before[k]],
    }


def checked_path(item: dict) -> Path:
    path = ROOT / item['path']
    assert hashlib.sha256(path.read_bytes()).hexdigest() == item['sha256'], item['path']
    return path


def validate_first_review(after_paths: dict[str, Path]) -> int:
    report = json.loads(REPORT.read_text())
    commit = report['baseline_commit']
    assert re.fullmatch(r'[0-9a-f]{40}', commit)
    for name, path in CATALOGS.items():
        before = records(subprocess.check_output(['git','show',f'{commit}:{path}'], cwd=ROOT, text=True))
        after = records(after_paths[name].read_text())
        delta = comparison(before, after)
        assert report['field_comparison'][name] == delta, f'incomplete field audit: {name}'
    sources = []
    # This is a historical audit: use its own date, not the active manifest.
    for domain, prefix in [('payment','payment'),('merchant','merchant-onboarding'),('user','user-onboarding'),('extension','onboarding-extension')]:
        path = ROOT / f'maintainer-contracts/{prefix}-source-lock-2026-10-08.json'
        lock = json.loads(path.read_text())
        previous = json.loads((ROOT / lock['previous_source_lock']['path']).read_text())
        old = {item['key']:item for item in previous['sources']}
        for item in lock['sources']:
            old_sha = old.get(item['key'], {}).get('sha256')
            sources.append({'domain':domain,'key':item['key'],'url':item['url'],'before_sha256':old_sha,'after_sha256':item['sha256'],'result':'added' if old_sha is None else 'unchanged' if old_sha==item['sha256'] else 'changed'})
    assert report['source_comparison'] == sources
    assert len(sources) == 78
    assert sum(item['result']=='added' for item in sources) == 7
    assert sum(item['result']=='changed' for item in sources) == 6
    assert sum(item['result']=='unchanged' for item in sources) == 65
    assert sum(item['after'] for item in report['field_comparison'].values()) == 6296
    # Protect all prior source bytes/locks and sandbox assets, including files
    # omitted by a current catalog. Comparing bytes avoids newline exceptions.
    paths = subprocess.check_output(['git','ls-tree','-r','--name-only',commit,'maintainer-contracts','local-sandbox'], cwd=ROOT, text=True).splitlines()
    protected = [path for path in paths if path.startswith('maintainer-contracts/official-sources/') or '/contracts/' in path or '/sample-packs/' in path or ('source-lock' in path and path.endswith('.json')) or path.startswith('maintainer-contracts/api-refresh')]
    for path in protected:
        original = subprocess.check_output(['git','show',f'{commit}:{path}'], cwd=ROOT)
        assert (ROOT / path).read_bytes() == original, f'historical evidence changed: {path}'
    return len(protected)


def validate_second_review(latest_path: Path, after_paths: dict | None = None, locks: dict | None = None) -> int:
    report = json.loads(latest_path.read_text())
    assert report['schema_version'] == 2
    assert checked_path(report['previous_api_review']) == REPORT
    before_paths = {key: checked_path(item) for key, item in report['baseline_catalogs'].items()}
    assert set(before_paths) == set(CATALOGS)
    # Baseline hashes are anchored to the immutable first-round review records.
    payment_prior = json.loads((ROOT / 'maintainer-contracts/api-refresh-payment-online-review-2026-10-08.json').read_text())
    onboarding_prior = json.loads((ROOT / 'maintainer-contracts/api-refresh-onboarding-online-review-2026-10-08.json').read_text())
    prior_catalogs = {'payment': payment_prior['catalogs']['payment'], **onboarding_prior['catalogs']}
    prior_names = {'payment': 'payment', 'merchant': 'merchant', 'user': 'user', 'extension': 'extension'}
    for key, path in before_paths.items():
        assert hashlib.sha256(path.read_bytes()).hexdigest() == prior_catalogs[prior_names[key]]['sha256'], key
    validate_first_review(before_paths)
    for key, relative in CATALOGS.items():
        current = after_paths[key] if after_paths is not None else ROOT / relative
        assert report['current_catalogs'][key]['path'] == relative
        assert hashlib.sha256(current.read_bytes()).hexdigest() == report['current_catalogs'][key]['sha256']
        delta = comparison(records(before_paths[key].read_text()), records(current.read_text()))
        assert delta == report['field_comparison'][key], f'incomplete second review: {key}'
    locks = locks or {
        'payment': PAYMENT_SOURCE_LOCK,
        'merchant-onboarding': ONBOARDING_SOURCE_LOCK,
        'user-onboarding': USER_ONBOARDING_SOURCE_LOCK,
        'onboarding-extension': ONBOARDING_EXTENSION_SOURCE_LOCK,
    }
    source_count = changed = 0
    seen = set()
    for item in report['source_comparison']:
        domain, key = item['domain'], item['key']
        assert (domain, key) not in seen
        seen.add((domain, key))
        current_lock = json.loads(locks[domain].read_text())
        before_lock = json.loads((ROOT / f'maintainer-contracts/{domain}-source-lock-{report["baseline_date"]}.json').read_text())
        old = next(s for s in before_lock['sources'] if s['key'] == key)
        new = next(s for s in current_lock['sources'] if s['key'] == key)
        for attr in ('url', 'filename', 'title'):
            assert item[attr] == old[attr] == new[attr], (key, attr)
        assert item['before_sha256'] == old['sha256']
        assert item['after_sha256'] == new['sha256']
        expected_path = f'maintainer-contracts/official-sources/{domain}/{current_lock["source_snapshot_id"]}/{new["filename"]}'
        assert item['local_path'] == expected_path
        assert hashlib.sha256((ROOT / expected_path).read_bytes()).hexdigest() == new['sha256']
        is_changed = old['sha256'] != new['sha256']
        assert item['changed'] == is_changed
        assert item['result'] == ('changed' if is_changed else 'unchanged')
        assert item['http_status'] == 200 and item['retrieved_at'].startswith(report['review_date'])
        source_count += 1
        changed += is_changed
    assert seen == {(domain, s['key']) for domain, path in locks.items() for s in json.loads(path.read_text())['sources']}
    assert source_count == report['scope']['official_documents'] == 78
    assert changed == report['scope']['changed_existing_documents'] == 8
    assert source_count-changed == report['scope']['unchanged_documents'] == 70
    assert sum(d['after'] for d in report['field_comparison'].values()) == report['scope']['field_paths'] == 6296
    for path, digest in report['immutable_evidence'].items():
        assert hashlib.sha256((ROOT / path).read_bytes()).hexdigest() == digest, f'pre-existing evidence changed: {path}'
    migrations = report['path_migrations']
    added = report['field_comparison']['payment']['added']
    removed = report['field_comparison']['payment']['removed']
    migrated = set()
    for migration in migrations:
        replacements = [(r, migration['to_prefix'] + r['path'][len(migration['from_prefix']):]) for r in removed if r['interface'] == migration['interface'] and (r['path'] == migration['from_prefix'] or r['path'].startswith(migration['from_prefix']+'.'))]
        assert len(replacements) == migration['count']
        for old, new_path in replacements:
            assert any(r['interface'] == old['interface'] and r['path'] == new_path for r in added)
            migrated.add((old['interface'], old['path']))
    assert len(migrated) == len(added) == len(removed) == 100
    delta = report['field_comparison']['payment']
    lock = json.loads(locks['payment'].read_text())
    for name in ('added', 'removed', 'changed'):
        assert lock['current_extension'][f'field_paths_{name}'] == len(delta[name])
    print(f'Second API review validated: 78 documents, 8 changed, 6296 paths; 100 migrations, {len(delta["changed"])} same-path changes; {len(report["immutable_evidence"])} immutable files')
    return 0


def validate_current_review(path: Path, after_paths: dict[str, Path] | None = None, locks: dict[str, Path] | None = None) -> int:
    report = json.loads(path.read_text())
    assert report['schema_version'] == 3
    previous = checked_path(report['previous_api_review'])
    assert previous == ROOT / 'maintainer-contracts/api-review-2026-10-10.json'
    baseline = {key: checked_path(item) for key, item in report['baseline_catalogs'].items()}
    prior_locks = {key: checked_path(item) for key, item in report['baseline_source_locks'].items()}
    validate_second_review(previous, baseline, prior_locks)
    for key, name in CATALOGS.items():
        current = after_paths[key] if after_paths is not None else ROOT / name
        assert report['current_catalogs'][key]['path'] == name
        assert hashlib.sha256(current.read_bytes()).hexdigest() == report['current_catalogs'][key]['sha256']
        actual = comparison(records(baseline[key].read_text()), records(current.read_text()))
        assert actual == report['field_comparison'][key], ('incomplete current field audit', key)
    expected_locks = locks or {'payment': PAYMENT_SOURCE_LOCK, 'merchant-onboarding': ONBOARDING_SOURCE_LOCK,
                      'user-onboarding': USER_ONBOARDING_SOURCE_LOCK, 'onboarding-extension': ONBOARDING_EXTENSION_SOURCE_LOCK}
    active = {key: json.loads(checked_path(item).read_text()) for key, item in report['current_source_locks'].items()}
    for key, item in report['current_source_locks'].items():
        assert checked_path(item) == expected_locks[key]
    audit = json.loads(checked_path(report['source_audit']).read_text())
    assert audit['source_count'] == 78
    domains = {'payment': 'payment', 'merchant_onboarding': 'merchant-onboarding', 'user_onboarding': 'user-onboarding', 'onboarding_extension': 'onboarding-extension'}
    seen = set()
    for row in audit['sources']:
        domain = domains[row['domain']]
        identity = domain, row['key']
        assert identity not in seen; seen.add(identity)
        old = next(s for s in json.loads(prior_locks[domain].read_text())['sources'] if s['key'] == row['key'])
        new = next(s for s in active[domain]['sources'] if s['key'] == row['key'])
        assert row['before_sha256'] == old['sha256'] and row['after_sha256'] == new['sha256']
        assert row['url'] == old['url'] == new['url']
        assert row['http_status'] == 200
        assert hashlib.sha256((ROOT / row['after_file']).read_bytes()).hexdigest() == new['sha256']
        assert row['byte_changed'] == (old['sha256'] != new['sha256'])
        assert 'field_review_error' not in row
    assert len(seen) == 78
    assert sum(row['byte_changed'] for row in audit['sources']) == 13
    assert sum(row['result'] == 'unchanged' for row in audit['sources']) == 65
    assert sum(item['after'] for item in report['field_comparison'].values()) == 6500
    for name, expected in report['immutable_evidence'].items():
        assert hashlib.sha256((ROOT / name).read_bytes()).hexdigest() == expected, name
    additions = [json.loads((ROOT / name).read_text()) for name in report['new_interface_locks']]
    assert sum(lock['totals']['interfaces'] for lock in additions) == 9
    assert sum(lock['totals']['field_paths'] for lock in additions) == 368
    assert report['scope']['total_apis'] == 67 and report['scope']['total_field_paths'] == 6868
    print('Current API review validated: 78 existing sources, 13 updates, 6500 base paths + 368 additional paths; all historical audit chains preserved')
    return 0


def validate_payout_review(path: Path, after_paths: dict[str, Path] | None = None,
                           locks: dict[str, Path] | None = None,
                           additional_locks: dict[str, Path] | None = None) -> int:
    from datetime import datetime
    from zoneinfo import ZoneInfo
    import difflib
    report = json.loads(path.read_text())
    assert report['schema_version'] == 4
    assert report['review_date'] == '2026-11-04'
    previous = checked_path(report['previous_api_review'])
    baseline = {key: checked_path(item) for key, item in report['baseline_catalogs'].items()}
    prior = {key: checked_path(item) for key, item in report['baseline_source_locks'].items()}
    validate_current_review(previous, {key: baseline[key] for key in CATALOGS}, prior)
    all_catalogs = {**CATALOGS,
        'payment-additions': 'huifu-pay-integration/references/payment-extension-complete-field-catalog.md',
        'merchant-account': 'huifu-merchant-onboarding/references/merchant-account-complete-field-catalog.md'}
    assert set(baseline) == set(report['current_catalogs']) == set(all_catalogs)
    for key, name in all_catalogs.items():
        original = subprocess.check_output(['git', 'show', report['baseline_commit'] + ':' + name], cwd=ROOT)
        assert baseline[key].read_bytes() == original, ('baseline must be original Git blob', key)
        current_catalog = after_paths[key] if after_paths is not None else ROOT / name
        assert report['current_catalogs'][key]['path'] == name
        assert hashlib.sha256(current_catalog.read_bytes()).hexdigest() == report['current_catalogs'][key]['sha256']
        assert comparison(records(original.decode()), records(current_catalog.read_text())) == report['field_comparison'][key]
    current = {key: checked_path(item) for key, item in report['current_source_locks'].items()}
    assert current == (locks or {'payment': PAYMENT_SOURCE_LOCK, 'merchant-onboarding': ONBOARDING_SOURCE_LOCK,
                                'user-onboarding': USER_ONBOARDING_SOURCE_LOCK, 'onboarding-extension': ONBOARDING_EXTENSION_SOURCE_LOCK})
    plan = json.loads(checked_path(report['plan_review']).read_text())
    checked_path(plan['plan'])
    assert plan['status'] == 'approved-for-implementation' and len(plan['reviews']) == 3
    assert all(row['status'] == 'no-unresolved-blockers' for row in plan['reviews'])
    manifest = json.loads((ROOT / 'skills-manifest.json').read_text())
    old_sources, new_sources = {}, {}
    def add_sources(target, lock, domain, additional=False):
        for source in lock['sources']:
            key = source['key']
            assert key not in target
            raw = source['path'] if additional else f"maintainer-contracts/official-sources/{domain}/{lock['source_snapshot_id']}/{source['filename']}"
            assert hashlib.sha256((ROOT / raw).read_bytes()).hexdigest() == source['sha256']
            target[key] = {**source, 'raw_path': raw}
    for domain in prior:
        add_sources(old_sources, json.loads(prior[domain].read_text()), domain)
        add_sources(new_sources, json.loads(current[domain].read_text()), domain)
    assert len(report['current_additional_sources']) == 2
    for row in report['current_additional_sources']:
        skill = row['skill']
        old = json.loads(checked_path(report['prior_additional_locks'][skill]).read_text())
        additive_path = additional_locks[skill] if additional_locks is not None else ROOT / manifest['skills'][skill]['additional_source_lock']
        lock = json.loads(additive_path.read_text())
        assert row['sources'] == lock['sources'] and row['totals'] == lock['totals'] and row['catalog'] == lock['catalog']
        add_sources(old_sources, old, '', True); add_sources(new_sources, lock, '', True)
    audit = json.loads(checked_path(report['source_audit']).read_text())
    assert len(old_sources) == 87 and len(new_sources) == 93
    assert len(audit['sources']) == 93
    seen = set()
    resolved = []
    for row in audit['sources']:
        key = row['key']; assert key not in seen; seen.add(key)
        new = new_sources[key]; old = old_sources.get(key)
        assert row['url'] == new['url'] and row['after_sha256'] == new['sha256']
        assert row['after_file'] == new['raw_path']
        assert row['http_status'] == 200
        assert datetime.fromisoformat(row['retrieved_at']).astimezone(ZoneInfo(report['snapshot_timezone'])).date().isoformat() == report['review_date']
        assert 'field_review_error' not in row
        if 'generic_parser_diagnostic' in row:
            assert row['semantic_resolution']['status'] == 'resolved-by-specialized-parsers'
            assert key in {'wechat_config', 'alipay_realname_query'}
            resolved.append(key)
        if old:
            assert row['before_sha256'] == old['sha256']
            assert row['baseline_file'] == old['raw_path'] and row['url'] == old['url']
            assert row['byte_changed'] == (old['sha256'] != new['sha256'])
            diff = ''.join(difflib.unified_diff((ROOT / old['raw_path']).read_text(encoding='utf-8-sig').splitlines(keepends=True),
                                              (ROOT / new['raw_path']).read_text(encoding='utf-8-sig').splitlines(keepends=True),
                                              fromfile=old['raw_path'], tofile=new['raw_path']))
            assert row['unified_diff'] == diff
        else:
            assert row['result'] == 'new' and row['unified_diff'] is None
    assert seen == new_sources.keys() and sorted(resolved) == ['alipay_realname_query', 'wechat_config']
    assert sum(row.get('byte_changed', False) for row in audit['sources'] if row['key'] in old_sources) == 8
    assert sum(row['result'] == 'unchanged' for row in audit['sources']) == 79
    assert sum(row['result'] == 'new' for row in audit['sources']) == 6
    assert audit['fetch_summary'] == {'success': 93, 'http_failures': 0, 'format_failures': 0}
    assert audit['semantic_parse_summary']['unresolved'] == 0
    # Specialized generator and independent raw parser resolve two generic-parser diagnostics.
    import generate_onboarding_extension_field_catalog as gen
    import validate_onboarding_extension_source_contract as independent
    extension_lock = json.loads(current['onboarding-extension'].read_text())
    extension_source_dir = ROOT / 'maintainer-contracts/official-sources/onboarding-extension' / extension_lock['source_snapshot_id']
    generated, _ = gen.build_catalog(extension_source_dir)
    extension_catalog = after_paths['extension'] if after_paths is not None else ROOT / CATALOGS['extension']
    assert generated == extension_catalog.read_text()
    if after_paths is None:
        independent.main()
    delta = report['field_comparison']['merchant']
    assert (len(delta['added']),len(delta['removed']),len(delta['changed'])) == (106,62,7)
    assert report['field_comparison']['payment-additions']['after'] - report['field_comparison']['payment-additions']['before'] == 198
    assert sum(v['after'] for v in report['field_comparison'].values()) == report['scope']['total_field_paths'] == 7110
    assert report['scope']['total_apis'] == 73
    checked_path(report['sdk_evidence'])
    for name, expected in report['immutable_evidence'].items():
        assert hashlib.sha256((ROOT / name).read_bytes()).hexdigest() == expected, name
    print('Payout API audit passed: all 93 sources, 87 comparisons, eight updates, six additions; six Git-anchored baselines, 7110 paths, full immutable history')
    return 0


def validate_onboarding_maintenance_review(path: Path, reviewed_commit: str | None = None) -> int:
    """Verify an independently dated onboarding refresh without advancing payment."""
    from datetime import datetime
    from zoneinfo import ZoneInfo
    import difflib
    report = json.loads(path.read_text())
    assert report['schema_version'] == 5 and report['review_kind'] == 'onboarding-only-refresh'
    manifest = json.loads(git_bytes(reviewed_commit, 'skills-manifest.json') if reviewed_commit
                          else (ROOT / 'skills-manifest.json').read_bytes())
    skill = 'huifu-merchant-onboarding'
    spec = manifest['skills'][skill]
    assert path == ROOT / spec['api_review']
    assert report['skill'] == skill and report['version_before'] == report['version_after'] == spec['version'] == '1.2.0'
    # These are historical review context, not permanent version locks on
    # unrelated Skills: they must remain independently upgradeable.
    for name, previous_spec in report['preserved_skills'].items():
        assert name != skill and previous_spec['root'] == name
    assert report['preserved_skills']['huifu-pay-integration']['api_review'] == report['previous_api_review']['path']
    previous_path = checked_path(report['previous_api_review'])
    previous = json.loads(previous_path.read_text())
    baseline = {name: checked_path(row) for name, row in report['baseline_catalogs'].items()}
    assert set(baseline) == set(previous['current_catalogs'])
    for name, item in previous['current_catalogs'].items():
        assert hashlib.sha256(baseline[name].read_bytes()).hexdigest() == item['sha256'], name
    old_locks = {name: checked_path(row) for name, row in report['baseline_source_locks'].items()}
    assert report['baseline_source_locks'] == previous['current_source_locks']
    old_additions = {name: checked_path(row) for name, row in report['prior_additional_locks'].items()}
    validate_payout_review(previous_path, baseline, old_locks, old_additions)
    prior_refresh_path = checked_path(report['previous_refresh'])
    prior_refresh = json.loads(prior_refresh_path.read_text())
    assert prior_refresh['api_source_date'] == previous['review_date']
    # Frozen files must also equal the predecessor's own package-source contracts.
    for name, row in prior_refresh['catalogs'].items():
        assert hashlib.sha256(baseline[name].read_bytes()).hexdigest() == row['sha256']
    old_add = json.loads(old_additions[skill].read_text())
    assert hashlib.sha256(baseline['merchant-account'].read_bytes()).hexdigest() == old_add['catalog']['sha256']
    catalogs = report['current_catalogs']
    assert set(catalogs) == {'merchant', 'user', 'extension', 'merchant-account'}
    for name, row in catalogs.items():
        assert row['path'] == {**CATALOGS, 'merchant-account': 'huifu-merchant-onboarding/references/merchant-account-complete-field-catalog.md'}[name]
        current = git_bytes(reviewed_commit, row['path']) if reviewed_commit else (ROOT / row['path']).read_bytes()
        assert hashlib.sha256(current).hexdigest() == row['sha256']
        actual = comparison(records(baseline[name].read_text()), records(current.decode()))
        assert actual == report['field_comparison'][name], ('incomplete refresh delta', name)
    current_locks = {name: checked_path(row) for name, row in report['current_source_locks'].items()}
    combined = json.loads((ROOT / spec['source_lock']).read_text())
    assert current_locks == {group.replace('_', '-'): checked_path(row)
                             for group, row in combined['source_locks'].items()}
    current_add = json.loads((ROOT / spec['additional_source_lock']).read_text())
    for key in ('skill', 'catalog', 'sources', 'totals'):
        assert report['current_additional_sources'][key] == current_add[key]
    before, after = {}, {}
    def collect(target, lock, group=None):
        for entry in lock['sources']:
            identity = group or 'merchant-account', entry['key']
            assert identity not in target
            source = entry['path'] if group is None else f"maintainer-contracts/official-sources/{group}/{lock['source_snapshot_id']}/{entry['filename']}"
            assert hashlib.sha256((ROOT / source).read_bytes()).hexdigest() == entry['sha256']
            target[identity] = {**entry, 'raw_path': source}
    for group, lock_path in current_locks.items():
        collect(before, json.loads(old_locks[group].read_text()), group)
        collect(after, json.loads(lock_path.read_text()), group)
    collect(before, old_add); collect(after, current_add)
    assert before.keys() == after.keys() and len(after) == 36
    audit = json.loads(checked_path(report['source_audit']).read_text())
    assert len(audit['sources']) == audit['source_count'] == 36
    seen = set()
    changed = []
    for row in audit['sources']:
        identity = row['directory'], row['key']
        assert identity not in seen; seen.add(identity)
        old, new = before[identity], after[identity]
        assert row['http_status'] == 200 and 'error' not in row
        assert row['url'] == old['url'] == new['url']
        assert row['baseline_file'] == old['raw_path'] and row['after_file'] == new['raw_path']
        assert row['before_sha256'] == old['sha256'] and row['after_sha256'] == new['sha256']
        assert datetime.fromisoformat(row['retrieved_at']).astimezone(ZoneInfo(report['snapshot_timezone'])).date().isoformat() == report['review_date']
        assert row['byte_changed'] == (old['sha256'] != new['sha256'])
        actual_diff = ''.join(difflib.unified_diff((ROOT / old['raw_path']).read_text(encoding='utf-8-sig').splitlines(keepends=True),
                                                (ROOT / new['raw_path']).read_text(encoding='utf-8-sig').splitlines(keepends=True),
                                                fromfile=old['raw_path'], tofile=new['raw_path']))
        assert row['unified_diff'] == actual_diff
        if row['byte_changed']: changed.append(identity)
    assert seen == after.keys() and changed == [('merchant-onboarding', 'business_open_modify')]
    assert audit['counts'] == {'changed': 1, 'unchanged': 35, 'failed': 0}
    deltas = report['field_comparison']
    assert all(not row[attribute] for row in deltas.values() for attribute in ('added', 'removed'))
    assert sum(len(row['changed']) for row in deltas.values()) == 1
    change = deltas['merchant']['changed'][0]
    assert change['interface'] == '商户业务开通修改'
    assert change['path'] == 'request.data.jxf_conf_info.jxf_bank_pay_info.jxf_bank_info.sign_start_date'
    assert change['before']['length'] == '`7`' and change['after']['length'] == '`8`'
    assert {k:v for k,v in change['before'].items() if k != 'length'} == {k:v for k,v in change['after'].items() if k != 'length'}
    assert sum(row['after'] for row in deltas.values()) == report['scope']['field_paths'] == 3578
    assert report['scope'] == {'official_documents': 36, 'changed_documents': 1, 'unchanged_documents': 35,
                               'interfaces': 36, 'field_paths': 3578, 'added': 0, 'removed': 0, 'changed': 1}
    # Final locks and refreshes are checked after report -> online -> refresh construction.
    from additional_source_bindings import additional_bindings
    additional_bindings(ROOT, spec)
    formal = json.loads((ROOT / spec['refresh_contract']).read_text())
    assert checked_path(formal['field_review']) == path
    source_review = json.loads(checked_path(formal['source_review']).read_text())
    assert source_review['field_review'] == formal['field_review']
    assert checked_path(source_review['source_audit']) == checked_path(report['source_audit'])
    print(f"Onboarding-only review passed: 36 official sources, one update / 35 unchanged; sign_start_date 7 -> 8; package version {spec['version']}, API snapshot {report['review_date']}; historical evidence preserved")
    return 0



def validate_query_expansion(path: Path, reviewed_commit: str | None = None) -> int:
    """Replay the 2026-11-22 online comparison against the original Git baseline."""
    from urllib.parse import urlsplit
    from payment_catalog_examples import redact_identifier_example

    audit = json.loads(path.read_text())
    assert audit['review_kind'] == 'payment-query-expansion'
    base = audit['base_commit']
    def baseline(name):
        return subprocess.check_output(['git', 'show', f'{base}:{name}'], cwd=ROOT)
    def old_json(name):
        return json.loads(baseline(name))
    def reviewed_bytes(name):
        if reviewed_commit:
            return subprocess.check_output(['git', 'show', f'{reviewed_commit}:{name}'], cwd=ROOT)
        return (ROOT / name).read_bytes()

    payment, onboarding = 'huifu-pay-integration', 'huifu-merchant-onboarding'
    before = old_json('skills-manifest.json')['skills']
    locks = {'payment': before[payment]['source_lock']}
    combined = old_json(before[onboarding]['source_lock'])
    locks.update({key.replace('_', '-'): item['path'] for key, item in combined['source_locks'].items()})
    expected = {}
    for directory, name in locks.items():
        lock = old_json(name)
        for row in lock['sources']:
            source = f"maintainer-contracts/official-sources/{directory}/{lock['source_snapshot_id']}/{row['filename']}"
            expected[row['url']] = (row['key'], source, row['sha256'], name)
    for skill in (payment, onboarding):
        name = before[skill]['additional_source_lock']
        for row in old_json(name)['sources']:
            expected[row['url']] = (row['key'], row['path'], row['sha256'], name)

    active = json.loads(reviewed_bytes('skills-manifest.json'))['skills'][payment]
    addition = json.loads(reviewed_bytes(active['additional_source_lock']))
    assert checked_path(addition['online_document_review']) == path
    prior = json.loads(checked_path(addition['previous_additional_source_lock']).read_text())
    assert [(e['key'], e['sha256']) for e in addition['sources'][:len(prior['sources'])]] == [
        (e['key'], e['sha256']) for e in prior['sources']]
    new = {r['url']: r for r in addition['sources'] if r['key'] in addition['new_source_keys']}
    rows = audit['sources']
    assert len(expected) == 93 and len(new) == 5 and expected.keys().isdisjoint(new)
    assert len(rows) == 98 and {r['url'] for r in rows} == expected.keys() | new.keys()
    assert sum(r['requested'] for r in rows) == audit['requested_urls'] == 71
    for row in rows:
        url = row['url']
        assert urlsplit(url).hostname == 'paas.huifu.com' and row['status'] == 200
        assert row['retrieved_at'].startswith(audit['date'])
        snapshot = checked_path({'path': row['snapshot'], 'sha256': row['sha256']})
        if url in expected:
            assert row['result'] == 'identical'
            assert (row['key'], row['snapshot'], row['sha256'], row['baseline_lock']) == expected[url]
            assert row['sha256'] == row['previous_sha256']
        else:
            assert row['requested'] and row['result'] == 'added' and row['previous_sha256'] is None
            assert row['key'] == new[url]['key'] and checked_path(new[url]) == snapshot
    release = json.loads(checked_path(addition['base_refresh_contract']).read_text())
    review = json.loads(checked_path(release['source_review']).read_text())
    previous_release = old_json(before[payment]['refresh_contract'])
    assert review['previous_source_review'] == previous_release['source_review']
    assert review['online_document_review'] == release['online_document_review']

    def verify_existing_fields(binding):
        catalog = reviewed_bytes(binding['path'])
        assert hashlib.sha256(catalog).hexdigest() == binding['sha256']
        old_records = records(baseline(binding['path']).decode())
        current = records(catalog.decode())
        for key, old in old_records.items():
            expected_row = old
            # The November release redacted only these five identifiers.
            if key[1].rsplit('.', 1)[-1] in {'sub_appid', 'open_id', 'sub_open_id', 'org_hf_seq_id', 'hf_seq_id'}:
                expected_row = {**old, 'name': redact_identifier_example(key[1], old['name']),
                                'description': redact_identifier_example(key[1], old['description'])}
            assert current[key] == expected_row, ('prior field contract changed', key)
        return old_records, current

    base_old, base_current = verify_existing_fields(review['catalogs']['payment'])
    assert base_old.keys() == base_current.keys()
    old_records, current = verify_existing_fields(addition['catalog'])
    added = current.keys() - old_records.keys()
    assert len(added) == 232 and len(current) == 668
    assert {title for title, _ in added} == {r['title'] for r in new.values()}
    print('Online audit validated: 93 identical sources, five new payment APIs and 232 added field paths')
    return 0


def validate_profit_detail_refresh(path: Path, spec: dict) -> int:
    from generate_additional_interface_catalog import build

    lock = json.loads((ROOT / spec['additional_source_lock']).read_text())
    catalog = checked_path(lock['catalog']).read_text()
    audit = json.loads(path.read_text())
    while audit['review_kind'] == 'payment-profit-detail-refresh':
        assert checked_path(lock['targeted_document_review']) == path
        prior = json.loads(checked_path(lock['previous_additional_source_lock']).read_text())
        key = audit['source_key']
        assert lock['updated_source_keys'] == [key] == ['profit-detail-query']
        before = {s['key']: s for s in prior['sources']}
        after = {s['key']: s for s in lock['sources']}
        assert before.keys() == after.keys() and [k for k in before if before[k] != after[k]] == [key]
        for row, evidence in [(before[key], audit['before']), (after[key], audit['after'])]:
            assert row['url'] == audit['url'] and row['path'] == evidence['path']
            assert checked_path(row) == checked_path(evidence)
        assert after[key]['snapshot_date'] == audit['review_date']
        assert after[key]['official_page_update'] == audit['official_page_update']
        # Same-day snapshots can predate a Git commit. Replay the immutable source lock.
        prior_catalog, _ = build(spec['root'], prior)
        assert hashlib.sha256(prior_catalog.encode()).hexdigest() == prior['catalog']['sha256']
        actual = comparison(records(prior_catalog), records(catalog))
        assert actual == audit['field_comparison']
        assert all(row['interface'] == after[key]['title']
                   for group in ('added', 'removed', 'changed') for row in actual[group])
        base = audit['base_commit']
        path = checked_path(audit['previous_api_review'])
        lock, catalog, audit = prior, prior_catalog, json.loads(path.read_text())
    assert audit['review_kind'] == 'payment-query-expansion' and re.fullmatch(r'[0-9a-f]{40}', base)
    validate_query_expansion(path, reviewed_commit=base)
    print('Profit detail refresh validated against the previous snapshot and catalog')
    return 0


def source_inventory(skills: dict, commit: str | None = None) -> dict:
    """Resolve every official URL through the selected manifest and its source locks."""
    def read(name):
        return git_bytes(commit, name) if commit else (ROOT / name).read_bytes()

    combined = json.loads(read(skills[ONBOARDING]['source_lock']))
    locks = [(PAYMENT, 'payment', skills[PAYMENT]['source_lock'])]
    for domain, binding in combined['source_locks'].items():
        assert hashlib.sha256(read(binding['path'])).hexdigest() == binding['sha256']
        locks.append((ONBOARDING, domain.replace('_', '-'), binding['path']))
    locks.extend((skill, None, skills[skill]['additional_source_lock']) for skill in (PAYMENT, ONBOARDING))
    inventory = {}
    for skill, domain, name in locks:
        lock = json.loads(read(name))
        for row in lock['sources']:
            raw_path = (f"maintainer-contracts/official-sources/{domain}/{lock['source_snapshot_id']}/{row['filename']}"
                        if domain else row['path'])
            assert hashlib.sha256(read(raw_path)).hexdigest() == row['sha256'], raw_path
            url = row['url']
            assert url not in inventory, url
            inventory[url] = (skill, row['key'], row['title'], name, raw_path, row['sha256'])
    return inventory


def source_field_delta(title: str, before: dict, after: dict) -> dict:
    """Project the published catalog rows onto the official page audit format."""
    delta = comparison({key: row for key, row in before.items() if key[0] == title},
                       {key: row for key, row in after.items() if key[0] == title})
    changes = []
    for row in delta['changed']:
        attributes = {key: {'before': value, 'after': row['after'][key]}
                      for key, value in row['before'].items() if value != row['after'][key]}
        changes.append({'path': row['path'], 'attributes': attributes})
    return {
        'before': delta['before'], 'after': delta['after'],
        'added': [row['path'] for row in delta['added']],
        'removed': [row['path'] for row in delta['removed']], 'changed': changes,
    }


def validate_existing_interface_refresh(path: Path, skills: dict, historical_payment_catalog: str | None = None) -> int:
    report = json.loads(path.read_text())
    assert report['schema_version'] == 8 and report['review_kind'] == 'existing-interface-refresh'
    base = report['baseline_commit']
    old_specs = json.loads(git_bytes(base, 'skills-manifest.json'))['skills']
    subprocess.run(['git', 'merge-base', '--is-ancestor', base, 'HEAD'], cwd=ROOT, check=True)
    # Existing snapshots, dated locks/reviews and sandbox fixtures remain independently replayable.
    subprocess.run(['git', 'diff', '--quiet', '--no-renames', '--diff-filter=DMT', base, '--',
                    'maintainer-contracts/official-sources', ':(exclude)maintainer-contracts/official-sources/subscription',
                    'maintainer-contracts/*source-lock-20??-??-??*.json',
                    'maintainer-contracts/*review-20??-??-??*.json', 'maintainer-contracts/api-refresh*.json',
                    'local-sandbox/contracts', 'local-sandbox/sample-packs'], cwd=ROOT, check=True)
    assert set(report['previous_api_reviews']) == {PAYMENT, ONBOARDING}
    previous = {}
    for skill, item in report['previous_api_reviews'].items():
        assert ROOT / skills[skill]['api_review'] == path
        assert item['path'] == old_specs[skill]['api_review']
        previous[skill] = checked_path(item)
        assert previous[skill].read_bytes() == git_bytes(base, item['path'])
    validate_onboarding_maintenance_review(previous[ONBOARDING], reviewed_commit=base)
    validate_profit_detail_refresh(previous[PAYMENT], old_specs[PAYMENT])

    audit = json.loads(checked_path(report['source_audit']).read_bytes())
    changed_pages = {row['title']: row['field_comparison'] for row in audit['sources'] if row['result'] == 'changed'}
    verified_pages = set()
    assert set(report['field_comparison']) == set(report['current_catalogs']) == set(CATALOGS)
    for domain, name in CATALOGS.items():
        binding = report['current_catalogs'][domain]
        assert binding['path'] == name
        if domain == 'payment' and historical_payment_catalog is not None:
            current_text = historical_payment_catalog
            assert hashlib.sha256(current_text.encode()).hexdigest() == binding['sha256']
        else:
            current_text = checked_path(binding).read_text()
        before_rows = records(git_bytes(base, name).decode())
        after_rows = records(current_text)
        assert comparison(before_rows, after_rows) == report['field_comparison'][domain], ('field audit differs from Git', domain)
        for title in {key[0] for key in before_rows} & changed_pages.keys():
            assert source_field_delta(title, before_rows, after_rows) == changed_pages[title], title
            verified_pages.add(title)
    assert verified_pages == changed_pages.keys()
    assert {key: checked_path(item) for key, item in report['current_source_locks'].items()} == {
        'payment': ROOT / skills[PAYMENT]['source_lock'], 'merchant': ONBOARDING_SOURCE_LOCK,
        'user': USER_ONBOARDING_SOURCE_LOCK, 'extension': ONBOARDING_EXTENSION_SOURCE_LOCK}
    for skill in (PAYMENT, ONBOARDING):
        extension = json.loads((ROOT / skills[skill]['additional_source_lock']).read_bytes())['catalog']
        assert checked_path(extension).read_bytes() == git_bytes(base, extension['path'])

    before = source_inventory(old_specs, base)
    after = source_inventory(skills)
    assert before.keys() == after.keys() and len(before) == audit['source_count'] == 98
    original_specs = json.loads(git_bytes(audit['baseline_commit'], 'skills-manifest.json'))['skills']
    assert all(original_specs[name] == old_specs[name] for name in (PAYMENT, ONBOARDING))
    assert set(audit['skills']) == {PAYMENT, ONBOARDING}
    timezone = ZoneInfo(audit['timezone'])
    recheck = report['recheck']
    assert recheck['date'] == report['review_date']
    assert datetime.fromisoformat(recheck['retrieved_at']).astimezone(timezone).date().isoformat() == recheck['date']
    audit_rows = {row['url']: row for row in audit['sources']}
    rechecked = {row['url']: row for row in recheck['documents']}
    assert len(audit_rows) == len(audit['sources']) and len(rechecked) == len(recheck['documents'])
    assert audit_rows.keys() == rechecked.keys() == after.keys()
    assert len(rechecked) == recheck['matched_sources']
    counts = {skill: {'version': old_specs[skill]['version'], 'pages': 0, 'changed': 0}
              for skill in (PAYMENT, ONBOARDING)}
    for url, row in audit_rows.items():
        skill, key, title, old_lock, old_file, old_sha = before[url]
        assert (row['skill'], row['key'], row['title']) == before[url][:3] == after[url][:3]
        assert (row['source_lock'], row['baseline_file'], row['baseline_sha256']) == (old_lock, old_file, old_sha)
        assert row['http_status'] == 200
        assert datetime.fromisoformat(row['retrieved_at']).astimezone(timezone).date().isoformat() == audit['date']
        new_sha = after[url][-1]
        retrieved = rechecked[url]
        assert row['retrieved_sha256'] == retrieved['sha256'] == new_sha, (key, 'published source digest differs')
        assert datetime.fromisoformat(retrieved['retrieved_at']).astimezone(timezone).date().isoformat() == recheck['date']
        assert row['result'] == ('identical' if old_sha == new_sha else 'changed'), key
        counts[skill]['pages'] += 1
        counts[skill]['changed'] += old_sha != new_sha
    assert counts == audit['skills']
    print(f"Existing-interface refresh validated against Git: {len(after)} sources, "
          f"{sum(group['changed'] for group in counts.values())} changed; all four field catalogs and both predecessor reviews verified")
    return 0


def validate_payment_document_correction(path: Path, skills: dict) -> int:
    from generate_payment_field_catalog import render_catalog

    report = json.loads(path.read_text())
    assert report['schema_version'] == 9
    spec = skills[PAYMENT]
    previous = report['previous_payment']
    previous_paths = {key: checked_path(item) for key, item in previous.items()}
    prior_spec = {**spec, **{key: item['path'] for key, item in previous.items()}}
    prior_skills = {**skills, PAYMENT: prior_spec}
    lock_path = checked_path(report['current_payment_source_lock'])
    assert lock_path == ROOT / spec['source_lock']
    lock = json.loads(lock_path.read_text())
    assert lock['previous_source_lock'] == previous['source_lock']
    additions = json.loads((ROOT / spec['additional_source_lock']).read_text())
    assert additions['previous_additional_source_lock'] == previous['additional_source_lock']
    release = json.loads((ROOT / spec['refresh_contract']).read_text())
    assert checked_path(release['previous_refresh']) == previous_paths['refresh_contract']
    assert checked_path(release['field_review']) == path
    previous_versions = json.loads(previous_paths['refresh_contract'].read_text())['version_state']
    assert all(previous_versions[name] == release['version_state'][name] == skills[name]['version']
               for name in (PAYMENT, ONBOARDING))

    old_catalog = render_catalog(previous_paths['source_lock'])
    validate_existing_interface_refresh(previous_paths['api_review'], prior_skills, old_catalog)
    catalog = checked_path(report['current_payment_catalog'])
    assert catalog == ROOT / CATALOGS['payment']
    delta = comparison(records(old_catalog), records(catalog.read_text()))
    assert report['field_comparison'] == {'payment': delta}

    before = source_inventory(prior_skills)
    after = source_inventory(skills)
    fetched = {row['url']: row for row in report['recheck']}
    assert len(fetched) == len(report['recheck']) == 98 and before.keys() == after.keys() == fetched.keys()
    changed = set()
    timezone = ZoneInfo(report['timezone'])
    for url, row in fetched.items():
        assert datetime.fromisoformat(row['retrieved_at']).astimezone(timezone).date().isoformat() == report['review_date']
        assert before[url][:3] == after[url][:3] and row['sha256'] == after[url][-1]
        if before[url][-1] != after[url][-1]:
            assert after[url][0] == PAYMENT
            changed.add(after[url][1])
    assert changed == set(report['changed_source_keys']) == set(lock['current_extension']['changed_source_keys'])
    print(f"Payment documentation correction validated: {len(fetched)} sources, {len(changed)} revised pages, "
          f"{len(delta['changed'])} revised field paths")
    return 0


def main() -> int:
    manifest = json.loads((ROOT / 'skills-manifest.json').read_text())
    onboarding_review = manifest['skills']['huifu-merchant-onboarding'].get('api_review')
    if onboarding_review and json.loads((ROOT / onboarding_review).read_text())['schema_version'] == 5:
        validate_onboarding_maintenance_review(ROOT / onboarding_review)
        previous_payment_review = json.loads((ROOT / onboarding_review).read_text())['previous_api_review']['path']
        if manifest['skills']['huifu-pay-integration'].get('api_review') == previous_payment_review:
            return 0
    latest = ROOT / manifest['skills']['huifu-pay-integration'].get('api_review', str(REPORT.relative_to(ROOT)))
    if json.loads(latest.read_text()).get('review_kind') == 'payment-document-correction':
        return validate_payment_document_correction(latest, manifest['skills'])
    if json.loads(latest.read_text()).get('schema_version') == 8:
        return validate_existing_interface_refresh(latest, manifest['skills'])
    if json.loads(latest.read_text()).get('review_kind') == 'payment-profit-detail-refresh':
        return validate_profit_detail_refresh(latest, manifest['skills']['huifu-pay-integration'])
    if json.loads(latest.read_text()).get('schema_version') == 6:
        return validate_query_expansion(latest)
    if latest == REPORT:
        protected = validate_first_review({key: ROOT / path for key, path in CATALOGS.items()})
        print(f'API review validated: 78 documents, 6296 paths; {protected} immutable historical files')
        return 0
    if json.loads(latest.read_text())['schema_version'] == 4:
        return validate_payout_review(latest)
    if json.loads(latest.read_text())['schema_version'] == 3:
        return validate_current_review(latest)
    return validate_second_review(latest)


if __name__ == '__main__':
    raise SystemExit(main())
