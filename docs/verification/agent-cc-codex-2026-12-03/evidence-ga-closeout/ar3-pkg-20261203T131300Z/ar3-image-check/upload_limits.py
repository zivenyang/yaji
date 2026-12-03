import hashlib, http.client, json, os, ssl, sys
base=os.environ["AR3_BASE_URL"]
ca=os.environ["AR3_CA_CERT"]
pw=os.environ["AR3_DEV_PASSWORD"]
out=os.environ["AR3_OUT"]
u=__import__("urllib.parse",fromlist=["urlsplit"]).urlsplit(base)
ctx=ssl.create_default_context(cafile=ca)
cookies={}
def req(method, path, payload=None, extra=None):
    body=None; headers={"Accept":"application/json"}
    if payload is not None:
        body=json.dumps(payload).encode(); headers["Content-Type"]="application/json"
    if cookies:
        headers["Cookie"]="; ".join(f"{k}={v}" for k,v in cookies.items())
    if extra: headers.update(extra)
    conn=http.client.HTTPSConnection(u.hostname,u.port,timeout=30,context=ctx)
    conn.request(method,path,body=body,headers=headers)
    r=conn.getresponse(); data=r.read()
    for k,v in r.getheaders():
        if k.lower()=="set-cookie":
            for part in v.split(","):
                kv=part.split(";",1)[0]
                if "=" in kv:
                    n,val=kv.split("=",1); cookies[n.strip()]=val.strip()
    try: obj=json.loads(data or b"{}")
    except Exception: obj={}
    conn.close()
    return r.status, obj
def code(obj):
    e=obj.get("error") or {}
    return e.get("code") or obj.get("code") or ""
res={}
st,login=req("POST","/api/auth/login",{"username":"linjian","password":pw})
csrf=login.get("csrfToken","")
res["login"]={"status":st,"hasCsrf":bool(csrf)}
if st!=200 or not csrf:
    json.dump(res,open(os.path.join(out,"upload-limits.json"),"w"),ensure_ascii=False); print(json.dumps(res)); sys.exit(1)
hx={"X-CSRF-Token":csrf}
sha="sha256:"+hashlib.sha256(b"ar3-image-limits").hexdigest()
def create(size, mode, part_size=None):
    payload={"filename":"index.html","size":size,"sha256":sha,"mode":mode}
    if part_size: payload["partSize"]=part_size
    st,obj=req("POST","/api/transfers/uploads",payload,hx)
    return {"status":st,"code":code(obj)}
res["singleTooLarge"]=create((10<<20)+1,"single")
res["multipartTooLarge"]=create((100<<20)+1,"multipart",10<<20)
budget=[]
for i in range(3):
    budget.append(create(100<<20,"multipart",10<<20))
res["budgetThree100MiB"]=budget
json.dump(res,open(os.path.join(out,"upload-limits.json"),"w"),ensure_ascii=False,indent=2)
ok=(res["singleTooLarge"]=={"status":413,"code":"upload_too_large"}
    and res["multipartTooLarge"]=={"status":413,"code":"upload_too_large"}
    and [b["status"] for b in budget]==[201,201,429]
    and budget[2]["code"]=="upload_budget_exceeded")
print(json.dumps(res,ensure_ascii=False))
sys.exit(0 if ok else 1)
