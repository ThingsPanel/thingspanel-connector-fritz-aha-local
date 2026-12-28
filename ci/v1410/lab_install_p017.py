#!/usr/bin/env python3
from lab_api import *
admin,tenant=init()
catalog=api('GET','/api/v1/plugin/catalog',admin)
entries=[c for c in catalog if c.get('id')=='fritz-aha-local']
assert len(entries)==1,'signed P017 catalog entry absent'
entry=entries[0]
print('Verified P017 listed from signed Agent catalog', {'id':entry.get('id'),'version':entry.get('version'),'service_identifier':entry.get('service_identifier')})
previous=entry.get('installation')
if previous:
    print('Reusing existing P017 install observation',previous.get('state'));row=previous
    if row.get('state')=='failed':
        raise RuntimeError('Fresh-run installation unexpectedly already failed')
else:
    assert entry.get('fields',{}).get('FRITZ_ALLOWED_CIDRS',{}).get('required') is True, 'required site CIDR field absent'
    assert entry.get('fields',{}).get('FRITZ_CONTROL_ASSETS',{}).get('default')=='{}', 'default-deny control field absent'
    row=api('POST','/api/v1/plugin/installs',admin,{'plugin_id':'fritz-aha-local','config':{'FRITZ_ALLOWED_CIDRS':'172.31.219.240/32'}},headers={'Idempotency-Key':'tp819-lab-p017-install-20261227'})
    print('P017 install accepted')
assert row.get('id')
for i in range(60):
    row=api('GET','/api/v1/plugin/installs/'+row['id'],admin)
    view={k:row.get(k) for k in ('id','plugin_id','state','desired','health','version','generation','op_step','error_code')}
    print('P017 install',view,flush=True)
    if row.get('state')=='enabled':
        assert row.get('config',{}).get('FRITZ_ALLOWED_CIDRS')=='172.31.219.240/32' and row.get('config',{}).get('FRITZ_CONTROL_ASSETS','{}')=='{}'
        print('PASS initial operator CIDR authorized and control assets default denied',flush=True)
        save_private('p017-install-evidence.json',view)
        break
    if row.get('state') in ('failed','disabled','error'):
        raise RuntimeError('P017 installation failed: '+str(view))
    time.sleep(5)
else: raise RuntimeError('P017 install deadline reached without enabled status')
