import { createContext, useContext, useReducer, useState, type Dispatch, type ReactNode, type SetStateAction } from 'react'
import { applyAdminCommand, type AdminCommand, type AdminOutcome } from './admin-actions'
import { demonstration, isDemoRoleActive, type Audit, type Data, type DemoRole, type Draft, type Role } from './domain'
import { seed } from './sample-data'

type Demo = {
  role: DemoRole; chooseRole:(role:DemoRole)=>void; data: Data; update:(transform:(data:Data)=>Data)=>void;
  accountOpen: boolean; setAccountOpen: Dispatch<SetStateAction<boolean>>;
  feedCounts: Record<string, number>; setFeedCounts: Dispatch<SetStateAction<Record<string, number>>>;
  adminOutcome: AdminOutcome|null; commitAdmin:(command:AdminCommand,reason:string)=>string;
}
const DemoContext = createContext<Demo | null>(null)
export const newId = (prefix: string) => `${prefix}-${globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`}`
export const today = () => new Intl.DateTimeFormat('sv-SE', {timeZone:'Asia/Shanghai'}).format(new Date())
const now = () => new Intl.DateTimeFormat('sv-SE', {timeZone:'Asia/Shanghai', dateStyle:'short', timeStyle:'short'}).format(new Date())

export function blankDraft(role: Role): Draft {
  return { id:newId('draft'), owner:demonstration[role].name, title:'', kind:'skill', goal:'', expected:'', example:'', method:'upload', source:'', visibility:'owner', version:'v1.0.0', notes:'', dependencies:'', tags:[], state:'draft', errors:[] }
}

type Session = Pick<Demo,'data'|'role'|'adminOutcome'>
type SessionAction = {type:'role';role:DemoRole}|{type:'update';transform:(data:Data)=>Data}|{type:'admin';command:AdminCommand;audit:Pick<Audit,'id'|'at'|'reason'>}

function sessionReducer(state:Session,action:SessionAction):Session {
  if (action.type==='role') {
    if (action.role&&!isDemoRoleActive(state.data.members,action.role)) return state
    return {...state,role:action.role,adminOutcome:null}
  }
  if (action.type==='admin') {
    const result=applyAdminCommand(state.data,state.role,action.command,action.audit)
    return {...state,data:result.data,adminOutcome:result.outcome}
  }
  const data=action.transform(state.data)
  if (data===state.data) return state
  const role=state.role&&isDemoRoleActive(data.members,state.role)?state.role:null
  return {...state,data,role}
}

export function DemoProvider({ children }: { children:ReactNode }) {
  const [session,dispatch] = useReducer(sessionReducer,{role:'author',data:seed,adminOutcome:null})
  const [accountOpen,setAccountOpen] = useState(false)
  const [feedCounts,setFeedCounts] = useState<Record<string,number>>({})
  function commitAdmin(command:AdminCommand,reason:string) {
    const id=newId('audit')
    dispatch({type:'admin',command,audit:{id,at:now(),reason}})
    return id
  }
  return <DemoContext.Provider value={{...session,chooseRole:role=>dispatch({type:'role',role}),update:transform=>dispatch({type:'update',transform}),commitAdmin,accountOpen,setAccountOpen,feedCounts,setFeedCounts}}>{children}</DemoContext.Provider>
}

export function useDemo() {
  const value = useContext(DemoContext)
  if (!value) throw new Error('DemoProvider is required')
  return value
}
