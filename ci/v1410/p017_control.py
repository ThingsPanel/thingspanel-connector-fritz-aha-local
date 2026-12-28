#!/usr/bin/env python3
"""Actual authenticated stock platform command API. Only disposable simulated AHA plugs."""
from lab_api import *
import ssl
from runtime_contract import assert_contract
import sys
import subprocess

admin, tenant = init()
state = read_private('p017-bound-ids.json')
assert set(state) == {'AHA','AHA_DENIED','REST','REST2','RESTPLUG'}
allowed, denied = state['AHA'], state['AHA_DENIED']
origin = 'https://172.31.219.240:8443'
ctx = ssl.create_default_context(cafile=str(ROOT.parent/'private'/'fixture-root.crt'))
# CLI uses only the private isolated bridge and its per-run CA; this is a read-only
# test witness, never a setter or a platform substitute.
witness = urllib.request.build_opener(urllib.request.ProxyHandler({}),NoRedirect(),urllib.request.HTTPSHandler(context=ctx))
def audit():
    with witness.open(origin+'/fixture/audit',timeout=5) as res:
        data=json.load(res)
    assert isinstance(data['allowed_state'],bool) and isinstance(data['denied_state'],bool)
    return data

def begin(label):
    print('START CONTROL '+label,flush=True)

def gate(label, cond):
    if not cond:
        print('FAIL_GATE CONTROL '+label,flush=True)
        raise AssertionError(label)
    print('PASS CONTROL '+label,flush=True)

def wait_gate(label, pred, seconds=120):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        try:
            if pred():
                gate(label,True)
                return
        except (RuntimeError,TimeoutError,urllib.error.URLError):
            pass
        time.sleep(2)
    gate(label,False)

def install_config(assets):
    install=read_private('p017-install-evidence.json')
    path='/api/v1/plugin/installs/'+install['id']
    begin('official install config API')
    old=api('GET',path,admin)
    values={'FRITZ_ALLOWED_CIDRS':'172.31.219.240/32','FRITZ_CONTROL_ASSETS':json.dumps(assets,separators=(',',':'))}
    row=api('PUT',path+'/config',admin,{'config':values})
    newgen=row.get('generation')
    assert row['id']==install['id'] and newgen is not None
    def enabled():
        latest=api('GET',path,admin)
        if latest.get('state')=='failed':
            raise AssertionError('official config update failed')
        return (latest.get('state')=='enabled' and latest.get('config',{}).get('FRITZ_CONTROL_ASSETS')==values['FRITZ_CONTROL_ASSETS'] and latest.get('config',{}).get('FRITZ_ALLOWED_CIDRS')==values['FRITZ_ALLOWED_CIDRS']
                and latest.get('generation',0)>old.get('generation',0))
    wait_gate('official site configuration applied',enabled,180)
    assert_contract(assets)

def send(device,want,key,token=tenant):
    response=api('POST','/api/v1/command/datas/pub',token,{
        'device_id':device,'identify':'set_switch',
        'value':json.dumps({'switch_state':want},separators=(',',':')),
        'idempotency_key':key,'ack_timeout_seconds':15,
    })
    assert response.get('status')=='accepted'
    message=response.get('message_id'); assert isinstance(message,str) and len(message)==36
    return message

def status(mid,token=tenant):
    val=api('GET','/api/v1/command/datas/status/'+mid,token)
    assert val.get('message_id')==mid
    return val

def actual_state(device,want):
    rows=api('GET','/api/v1/telemetry/datas/current/'+device,tenant)
    return any(x.get('key')=='switch_state' and x.get('device_id')==device and x.get('value') is want for x in rows)

def historical_state(device,want):
    now=int(time.time())
    data=api('GET','/api/v1/telemetry/datas/history',tenant,query={'device_id':device,'key':'switch_state','start_time':now-600,'end_time':now+2})
    return isinstance(data,list) and any(x.get('device_id')==device and x.get('key')=='switch_state' and x.get('value') is want for x in data)

# Ensure both modeled commands really exist in the platform before any send.
begin('tenant model query')
for info in [allowed,denied]:
    data=api('GET','/api/v1/device/model/commands',tenant,query={'device_template_id':info['template_id'],'page':1,'page_size':10})
    rows=data.get('list',[]) if isinstance(data,dict) else data
    candidates=[x for x in rows if x.get('data_identifier')=='set_switch']
    assert len(candidates)==1 and json.loads(candidates[0]['params'])[0]['param_type']=='Boolean'
gate('tenant model explicit Boolean command',True)

# Never assume a site-config setting is active until official enabled state and
# observed telemetry prove plugin startup/reconciliation. Allow initial polling.
install_config({allowed['device_id']:{'endpoint':origin,'ain':'087611234567'}})
wait_gate('both bindings remain monitored',lambda:actual_state(allowed['device_id'],False) and actual_state(denied['device_id'],False))
# After Agent reconfiguration, healthy initial telemetry can be cached; leave
# sufficient bounded time for exact per-device MQTT connection/subscription.
time.sleep(15)
before=audit()
gate('synthetic initial state and no writes',before=={'allowed_state':False,'denied_state':False,'allowed_writes':0,'denied_writes':0,'independent_readbacks':0,'mismatch_readbacks':0})

# Real native durable command routed through actual authenticated tenant, owner,
# stock MQTT broker, connector, synthetic vendor HTTPS setter and separate readback.
begin('actual native command API allowed target')
mid=send(allowed['device_id'],True,'tp819-p017-on')
wait_gate('native durable receipt after independent readback',lambda:status(mid).get('status')=='device_reported_success',45)
a=audit()
gate('one real simulated write and independent readback',a['allowed_writes']==1 and a['allowed_state'] is True and a['denied_writes']==0 and a['independent_readbacks']==1)
wait_gate('post-command current true through tenant API',lambda:actual_state(allowed['device_id'],True),80)
wait_gate('post-command history true and false through tenant API',lambda:historical_state(allowed['device_id'],True) and historical_state(allowed['device_id'],False),80)
gate('native idempotent replay returns same receipt',send(allowed['device_id'],True,'tp819-p017-on')==mid)
time.sleep(3)
gate('idempotent replay did not repeat write',audit()==a)

# Exact other AIN has similar switch capability, active binding and explicit
# tenant opt-in, but operator allowlist excludes its binding. No action allowed.
begin('actual native command API unapproved binding')
other=send(denied['device_id'],True,'tp819-p017-denied')
negative={'device_reported_failure','expired','timed_out','ack_timeout','delivery_failed','publish_failed','timeout','broker_rejected','failed','unknown','fenced'}
wait_gate('cross-binding command did not succeed',lambda:status(other).get('status') in negative,75)
gate('unapproved binding has no simulated write',audit()==a and actual_state(denied['device_id'],False))

# Reject an actual second tenant at the platform, not a synthetic connector stub.
# New user belongs to a separate tenant per stock /user admin route.
begin('foreign tenant creation and authorization check')
foreign={'email':'tp819-lab-foreign@example.invalid','password':'Aa9!'+secrets.token_hex(9)}
api('POST','/api/v1/user',admin,{**foreign,'name':'TP819 Foreign Lab','phone_number':'2025550199','remark':'isolated cross-tenant negative'})
foreign_token=login(foreign)
try:
    send(allowed['device_id'],False,'tp819-p017-cross-tenant',foreign_token)
except RuntimeError:
    pass
else:
    gate('foreign tenant rejected by platform',False)
gate('foreign tenant rejected by platform',True)
gate('foreign tenant received no target write',audit()==a)

# The fixture ACKs OFF but never changes state; independent readback must make
# the connector report failure, not report success from ACK alone.
time.sleep(10)
begin('actual native command API mismatch fixture')
failed=send(allowed['device_id'],False,'tp819-p017-off-mismatch')
wait_gate('valid vendor ACK with mismatched readback reports failure',lambda:status(failed).get('status')=='device_reported_failure',45)
b=audit()
gate('failed readback did not fabricate state',b['allowed_writes']==2 and b['allowed_state'] is True and b['denied_writes']==0 and b['independent_readbacks']==2 and b['mismatch_readbacks']==1 and actual_state(allowed['device_id'],True))

# Remove operator authorization through official config API, not direct env,
# reconfigure the Agent, wait and submit a separate native command.
install_config({})
time.sleep(15)
begin('actual native command API revoked binding')
revoked=send(allowed['device_id'],False,'tp819-p017-revoked')
wait_gate('revoked native command did not succeed',lambda:status(revoked).get('status') in negative,75)
gate('revoked binding no new simulated write',audit()==b)
# Read only the test credential issued by the actual platform, for an ACL check
# after revocation of this candidate's control opt-in. The probe never publishes a valid command.
begin('stock broker device principal ACL probe')
detail=api('GET','/api/v1/device/detail/'+allowed['device_id'],tenant)
v=detail.get('voucher')
if isinstance(v,str): v=json.loads(v)
assert isinstance(v,dict) and isinstance(v.get('username'),str) and v['username']
probe={'username':v['username'],'password':v.get('password') or '',
       'own':allowed['platform_number'],'other':denied['platform_number'],'mode':'acl'}
save_private('p017-acl-probe.private.json',probe)
program=str(ROOT.parent/'private'/'p017-acl-probe')
subprocess.run([program],input=json.dumps(probe),text=True,check=True)
gate('ACL probe did not change synthetic equipment',audit()==b)
print('PASS CONTROL all native command/readback/negative gates',flush=True)
