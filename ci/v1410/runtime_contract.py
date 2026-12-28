"""Verify actual isolated official Agent-managed container runtime settings."""
import json, os, re, subprocess

def assert_contract(expected_assets):
    agent='tp-agent-'+os.environ['TP819_PROJECT']
    assert re.fullmatch(r'tp-agent-tp819-ci-[0-9]+-[0-9]+',agent)
    ledger=json.loads(subprocess.check_output(['docker','exec',agent,'cat','/run/agent/state/state.json.activation'],stderr=subprocess.DEVNULL,timeout=20))
    entry=ledger.get('instances',{}).get('fritz-aha-local',{})
    cid=entry.get('container_id','')
    assert re.fullmatch(r'[0-9a-f]{64}',cid) and entry.get('started') and not entry.get('revoked')
    # Do not print inspect output: it contains the private runtime token.
    data=json.loads(subprocess.check_output(['docker','inspect',cid],stderr=subprocess.DEVNULL,timeout=20))[0]
    assert data['Id']==cid and data['State']['Running']
    env=dict(v.split('=',1) for v in data['Config']['Env'] if '=' in v)
    assert env.get('FRITZ_ALLOWED_CIDRS')=='172.31.219.240/32'
    assert env.get('SERVICE_SYNC_INTERVAL')=='10s'
    assert json.loads(env.get('FRITZ_CONTROL_ASSETS','{}'))==expected_assets
    assert env.get('CONNECTOR_SERVICE_IDENTIFIER')=='fritz-aha-local'
    print('PASS CONTROL actual Agent runtime required CIDR ten-second reconciliation and exact asset authorization',flush=True)

if __name__=='__main__':
    assert_contract({})
