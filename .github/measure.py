"""First and warm calls of the five functions, over restarts of gooey serve.
python3 measure.py GOOEY PAGE NEW_FOLDER [RESTARTS]   (starts only its own gooey)"""
import http.client,json,os,re,statistics as st,subprocess,sys,time
exe,page,home=map(os.path.abspath,sys.argv[1:4]); runs=int((sys.argv+['20'])[4])
os.makedirs(home)
env={'PATH':os.environ['PATH'],'HOME':home,'XDG_CACHE_HOME':home+'/cache','XDG_CONFIG_HOME':home+'/config'}
L=['rust','typescript','python','csharp','go']
def start(*more):
    t=time.perf_counter()
    p=subprocess.Popen([exe,'serve','--listen','127.0.0.1:0',*more,page],env=env,stdin=subprocess.DEVNULL,stdout=subprocess.PIPE,text=True)
    port=None
    for line in p.stdout:
        m=re.search(r'http://127.0.0.1:(\d+)/',line)
        if m and not port: port=int(m[1])
        if 'ctrl+c stops' in line: break
    return p,port,(time.perf_counter()-t)*1e3
def call(c,l):
    t=time.perf_counter()
    c.request('POST',f'/functions/hello/{l}/Greet',json.dumps(['gooey']),{'Content-Type':'application/json'})
    r=c.getresponse(); b=r.read(); d=(time.perf_counter()-t)*1e3
    assert r.status==200,b
    return d,r.headers['Gooey-Instance'],r.headers['Server-Timing']
p,_,first=start(); p.terminate(); p.wait()
print(f'start with nothing compiled: {first:.0f} ms')
for title,more,want in (('PLAIN',(),'started'),('WITH --warm 1',('--warm','1'),'warm')):
    cold={l:[] for l in L}; warm={l:[] for l in L}; boots=[]; tm={}
    for i in range(runs):
        p,port,b=start(*more); boots.append(b)
        c=http.client.HTTPConnection('127.0.0.1',port); c.connect()
        c.request('GET','/functions'); c.getresponse().read()
        for l in L[i%5:]+L[:i%5]:
            d,k,t=call(c,l); assert k==want,k; cold[l].append(d); tm.setdefault(l,t)
            for _ in range(50):
                d,k,_t=call(c,l); assert k=='warm',k; warm[l].append(d)
        p.terminate(); p.wait()
    print(f'{title}: gooey ready after {st.median(boots):.0f} ms (median)')
    for l in L: print(f'  {l:11} first call median {st.median(cold[l]):7.2f} best {min(cold[l]):7.2f} worst {max(cold[l]):7.2f} | warm median {st.median(warm[l]):5.2f} | {tm[l]}')
