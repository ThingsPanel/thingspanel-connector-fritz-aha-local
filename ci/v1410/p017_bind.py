#!/usr/bin/env python3
from lab_api import *
import pathlib, sys, re, ssl, xml.etree.ElementTree as ET
phase="GLOBAL startup"
def mark(label):
    global phase
    phase=label
    print('START BIND '+label,flush=True)
def done():
    print('PASS BIND '+phase,flush=True)
def die(typ,err,tb):
    # Do not include arbitrary messages, IDs, voucher data or traceback in public artifact.
    code=re.search(r'(?:HTTP (\d{3}), code (\d+|None)|returned code (\d+))',str(err))
    detail=''
    if code:detail=' API-status-'+str(code.group(1) or 'envelope')+'-code-'+str(code.group(2) or code.group(3))
    print('FAIL_GATE BIND '+phase+' '+typ.__name__+detail,flush=True)
    sys.__excepthook__(typ,err,tb)
sys.excepthook=die
mark('GLOBAL test fixture TLS and explicit challenge')
witness=urllib.request.build_opener(urllib.request.ProxyHandler({}),NoRedirect(),urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=str(ROOT.parent/'private'/'fixture-root.crt'))))
base='https://172.31.219.240:8443'
def fixture(path,body=None):
    req=urllib.request.Request(base+path,data=body,headers={'Content-Type':'application/x-www-form-urlencoded'} if body else {})
    with witness.open(req,timeout=15) as res: return res.read(100000)
challenge=ET.fromstring(fixture('/login_sid.lua?version=2'))
assert challenge.findtext('Challenge')=='2$10000$5A1711$2000$5A1722'
response=urllib.parse.urlencode({'username':'fixture','response':'5A1722$1798a1672bca7c6463d6b245f82b53703b0f50813401b03e4045a5861e689adb'}).encode()
sid=ET.fromstring(fixture('/login_sid.lua?version=2',response)).findtext('SID')
assert re.fullmatch('[0-9a-f]{16}',sid) and sid!='0000000000000000'
tree=ET.fromstring(fixture('/webservices/homeautoswitch.lua?'+urllib.parse.urlencode({'switchcmd':'getdevicelistinfos','sid':sid})))
assert tree.tag=='devicelist' and len(tree.findall('device'))==2
assert all(d.findtext('switch/state')=='0' for d in tree.findall('device'))
model=os.environ.get('TP819_P017_CONTROL_MODEL','200')
assert model in ('200','210')
expected={'087611234567':'FRITZ!DECT '+model,'087610000000':'FRITZ!DECT '+('210' if model=='200' else '200')}
assert {d.attrib['identifier'].replace(' ',''):d.attrib['productname'] for d in tree.findall('device')}==expected
assert all(d.attrib['manufacturer']=='AVM' and int(d.attrib['functionbitmask'])&(1<<9) for d in tree.findall('device'))
done()
mark('GLOBAL authenticated tenant init')
admin,tenant=init()
done()
mark('GLOBAL installed service and form')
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
done()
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
        mark(task+' service access create')
        a=api('POST','/api/v1/service/access',tenant,{'name':'TP819-LAB-'+task,'service_plugin_id':plugin_id,'voucher':voucher},headers={'Idempotency-Key':'tp819-lab-p017-'+task+'-access'})
        persist(task,{'access_id':a['id']});print(task,'Created tenant service access',a['id']);done()
    current=state[task]
    mark(task+' discover via platform')
    discovered=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})
    records=discovered.get('list',[]) if isinstance(discovered,dict) else []
    assert len(records)==1,(task,'expected one actual discovered device')
    device=records[0]
    assert device.get('device_number') and device.get('protocol_config'),(task,'discovery identity incomplete')
    print(task,'Actual platform discovered external ID',device['device_number'],'remote ID',json.loads(device['protocol_config']).get('remote_id'));done()
    if not current.get('template_id'):
        mark(task+' template create')
        t=api('POST','/api/v1/device/template',tenant,{'name':'TP819-LAB-'+task+'-'+profile_name,'description':'Synthetic lab fixture; no real equipment'})
        if isinstance(t,dict) and t.get('id'):tid=t['id']
        else:
            items=api('GET','/api/v1/device/template',tenant,query={'name':'TP819-LAB-'+task+'-'+profile_name,'page':1,'page_size':10})
            hits=[x for x in items['list'] if x.get('name')=='TP819-LAB-'+task+'-'+profile_name]
            assert len(hits)==1
            tid=hits[0]['id']
        persist(task,{'template_id':tid});done()
        mark(task+' telemetry model create')
        for field in profile['legacy_thing_model']['telemetry']:
            api('POST','/api/v1/device/model/telemetry',tenant,{**field,'device_template_id':tid})
        done()
        if mode=='aha':
            mark(task+' command model create')
            params=[{'data_identifier':'switch_state','data_name':'Explicit state','param_type':'Boolean','required':True}]
            api('POST','/api/v1/device/model/commands',tenant,{'device_template_id':tid,'data_identifier':'set_switch','data_name':'Set switch','params':json.dumps(params),'description':'Synthetic explicit Boolean switch state only'});done()
        print(task,'Created actual Thing Model with',len(profile['legacy_thing_model']['telemetry']),'fields',tid)
    current=state[task]
    if not current.get('config_id'):
        mark(task+' device config create')
        new=api('POST','/api/v1/device_config',tenant,{'name':'TP819-LAB-'+task+'-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':current['template_id']})
        assert isinstance(new,dict) and new.get('id'),'config create did not give ID'
        persist(task,{'config_id':new['id']});print(task,'Created device template/config',new['id']);done()
    current=state[task]
    if not current.get('device_id'):
        mark(task+' actual device binding')
        result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':current['access_id'],'device_list':[{'device_name':'TP819-LAB-'+task,'device_number':device['device_number'],'device_config_id':current['config_id'],'protocol_config':device['protocol_config']}]})
        # API returns device rows; save only IDs, never vouchers.
        if isinstance(result,list) and len(result)==1:d=result[0]
        else:
            rows=api('GET','/api/v1/device',tenant,query={'name':'TP819-LAB-'+task,'page':1,'page_size':10})
            hits=[r for r in rows['list'] if r.get('name')=='TP819-LAB-'+task]
            assert len(hits)==1
            d=hits[0]
        assert d.get('id');done()
        mark(task+' actual platform number')
        # The official /device/list route is an unbound gateway/subdevice
        # selector returning an array, NOT a paginated tenant-device lookup.
        # Fetch the authenticated exact bound UUID from the official detail API.
        detail=api('GET','/api/v1/device/detail/'+d['id'],tenant)
        assert isinstance(detail,dict) and detail.get('id')==d['id'] and detail.get('device_number'),'actual platform device number absent'
        persist(task,{'device_id':d['id'],'device_number':device['device_number'],'platform_number':detail['device_number'],'expected':expected}); print(task,'Actual platform bound device',d['id']);done()
print('BIND COMPLETE')
