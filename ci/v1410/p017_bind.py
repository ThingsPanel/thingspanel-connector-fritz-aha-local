#!/usr/bin/env python3
from lab_api import *
import pathlib
admin,tenant=init()
catalog=api('GET','/api/v1/plugin/catalog',admin)
installation=next(e['installation'] for e in catalog if e['id']=='fritz-aha-local')
if installation['state']!='enabled':raise RuntimeError('Plugin is not enabled; do not create bindings')
plugin=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'fritz-aha-local'})
print('Service plugin info keys',list(plugin) if isinstance(plugin,dict) else type(plugin).__name__)
plugin_id=plugin.get('id') if isinstance(plugin,dict) else None
if not plugin_id:raise RuntimeError('No installed service-plugin ID')
form=api('GET','/api/v1/service/access/voucher/form',tenant,query={'service_plugin_id':plugin_id})
assert 'endpoint' in json.dumps(form) and 'password' in json.dumps(form), 'actual platform voucher form missing required properties'
print('Platform service plugin registry & voucher form OK')
root=pathlib.Path(__file__).resolve().parent
statefile='p017-bound-ids.json'
try: state=read_private(statefile)
except FileNotFoundError: state={}
def persist(task,values):
    state.setdefault(task,{}).update(values);save_private(statefile,state)
for task,mode,ain,expected in [
    ('AHA','aha','087611234567',{'power':0,'energy':1.2,'voltage':230,'temperature':21.5,'switch_state':False}),
    ('AHA_DENIED','aha','087610000000',{'power':0,'energy':1.2,'voltage':230,'temperature':21.5,'switch_state':False}),
    ('REST','rest','GRID-1',{'power':320,'energy':12.5}),
    ('REST2','rest','GRID-2',{'power':0,'energy':7.25}),
    ('RESTPLUG','rest','PLUG-REST',{'power':12.34,'energy':0.999,'voltage':230,'temperature':20.4,'current':0.2,'switch_state':False})]:
    profile_name=mode+'-'+ain
    profile={'legacy_thing_model':{'telemetry':[{'data_identifier':k,'data_name':k,'unit':{'power':'W','energy':'kWh','voltage':'V','temperature':'°C','current':'A','switch_state':''}[k],'data_type':'Boolean' if isinstance(expected[k],bool) else 'Number','read_write_flag':'R','description':''} for k in expected]}}
    cfg={'endpoint':'https://172.31.219.240:8443' if mode=='aha' else 'http://172.31.219.240:8080','username':'fixture','password':'1example!','api':mode,'ain':ain,'interval_seconds':10}
    if mode=='aha':cfg['enable_switch_control']=True
    voucher=json.dumps(cfg,separators=(',',':'))
    persist(task,{'voucher':voucher})
    current=state.get(task,{})
    if not current.get('access_id'):
        a=api('POST','/api/v1/service/access',tenant,{'name':'TP819-LAB-'+task,'service_plugin_id':plugin_id,'voucher':voucher},headers={'Idempotency-Key':'tp819-lab-p017-'+task+'-access'})
        persist(task,{'access_id':a['id']});print(task,'Created tenant service access',a['id'])
    current=state[task]
    discovered=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})
    records=discovered.get('list',[]) if isinstance(discovered,dict) else []
    assert len(records)==1,(task,'expected one actual discovered device')
    device=records[0]
    assert device.get('device_number') and device.get('protocol_config'),(task,'discovery identity incomplete')
    print(task,'Actual platform discovered external ID',device['device_number'],'remote ID',json.loads(device['protocol_config']).get('remote_id'))
    if not current.get('template_id'):
        t=api('POST','/api/v1/device/template',tenant,{'name':'TP819-LAB-'+task+'-'+profile_name,'description':'Synthetic lab fixture; no real equipment'})
        if isinstance(t,dict) and t.get('id'):tid=t['id']
        else:
            items=api('GET','/api/v1/device/template',tenant,query={'name':'TP819-LAB-'+task+'-'+profile_name,'page':1,'page_size':10})
            hits=[x for x in items['list'] if x.get('name')=='TP819-LAB-'+task+'-'+profile_name]
            assert len(hits)==1
            tid=hits[0]['id']
        persist(task,{'template_id':tid})
        for field in profile['legacy_thing_model']['telemetry']:
            api('POST','/api/v1/device/model/telemetry',tenant,{**field,'device_template_id':tid})
        if mode=='aha':
            params=[{'data_identifier':'switch_state','data_name':'Explicit state','param_type':'Boolean','required':True}]
            api('POST','/api/v1/device/model/commands',tenant,{'device_template_id':tid,'data_identifier':'set_switch','data_name':'Set switch','params':json.dumps(params),'description':'Synthetic explicit Boolean switch state only'})
        print(task,'Created actual Thing Model with',len(profile['legacy_thing_model']['telemetry']),'fields',tid)
    current=state[task]
    if not current.get('config_id'):
        new=api('POST','/api/v1/device_config',tenant,{'name':'TP819-LAB-'+task+'-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':current['template_id']})
        assert isinstance(new,dict) and new.get('id'),'config create did not give ID'
        persist(task,{'config_id':new['id']});print(task,'Created device template/config',new['id'])
    current=state[task]
    if not current.get('device_id'):
        result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':current['access_id'],'device_list':[{'device_name':'TP819-LAB-'+task,'device_number':device['device_number'],'device_config_id':current['config_id'],'protocol_config':device['protocol_config']}]})
        # API returns device rows; save only IDs, never vouchers.
        if isinstance(result,list) and len(result)==1:d=result[0]
        else:
            rows=api('GET','/api/v1/device/list',tenant,query={'name':'TP819-LAB-'+task,'page':1,'page_size':10})
            hits=[r for r in rows['list'] if r.get('name')=='TP819-LAB-'+task]
            assert len(hits)==1
            d=hits[0]
        assert d.get('id')
        rows=api('GET','/api/v1/device/list',tenant,query={'name':'TP819-LAB-'+task,'page':1,'page_size':10})
        hits=[x for x in rows['list'] if x.get('id')==d['id']]
        assert len(hits)==1 and hits[0].get('device_number'),'actual platform device number absent'
        persist(task,{'device_id':d['id'],'device_number':device['device_number'],'platform_number':hits[0]['device_number'],'expected':expected}); print(task,'Actual platform bound device',d['id'])
print('BIND COMPLETE')
