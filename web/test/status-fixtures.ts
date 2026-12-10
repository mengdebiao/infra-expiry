import type { SystemStatus, RuntimeDiagnostics } from '../src/types.ts';
export function statusFixture(state: 'healthy'|'warning'|'unknown' = 'healthy'): SystemStatus {
 const timestamp=new Date().toISOString();
 return {state,timestamp,valid_for_seconds:90,next_check_at:timestamp,next_reminder_at:timestamp,components:[
 {code:'scheduler',title:'自动调度',state:state==='warning'?'warning':state,message:state==='warning'?'自动检测未按计划推进。':'最近运行周期已成功完成。',since:state==='warning'?timestamp:null,last_success_at:timestamp,last_error_at:null,recovered_at:null,action:'activity?tab=jobs'},
 {code:'worker',title:'任务执行',state:'healthy',message:'任务执行器正常。',since:null,last_success_at:timestamp,last_error_at:null,recovered_at:null,action:'activity?tab=jobs'},
 {code:'bark',title:'Bark 通知',state:'disabled',message:'通知渠道未启用。',since:null,last_success_at:null,last_error_at:null,recovered_at:null,action:'settings?section=notifications'},
 ]};
}
export function diagnosticsFixture(state: 'healthy'|'warning'|'unknown'='healthy'): RuntimeDiagnostics {
 return {timestamp:new Date().toISOString(),status:statusFixture(state),uptime_seconds:3600,http:[{method:'GET',route:'/api/v1/domains/{id}',requests:3,client_errors:1,server_errors:0,mean_ms:2,max_ms:4,duration_buckets:[3,0]}],duration_bucket_upper_ms:[10],
 database:{max_open_connections:4,open_connections:2,in_use:1,idle:1,wait_count:0,wait_duration_ms:0},
 go_runtime:{heap_alloc_bytes:25690112,heap_in_use_bytes:33554432,goroutines:8,gc_cycles:2,memory_limit_bytes:134217728},
 automation:{running:true,workers:2,capacity:100,pending:4,active:2,ready:3,retry_waiting:1,oldest_wait_seconds:65,oldest_ready_seconds:10,worker_errors:1,scheduler_errors:2,last_error_at:new Date().toISOString(),last_progress_at:new Date().toISOString(),execution_attempts:10,mean_attempt_ms:1250,max_attempt_ms:2500,outcomes:{succeeded:7,failed:1,cancelled:1,pending:1},scheduler:{last_attempt_at:new Date().toISOString(),stale_after_seconds:90},worker:{last_attempt_at:new Date().toISOString(),stale_after_seconds:90.5,unresponsive_workers:0},notification:{enabled:false,configured:false,last_attempt_at:null,last_result:null}}};
}
