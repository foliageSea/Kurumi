$ErrorActionPreference = "Stop"
$sid = [int]$env:KURUMI_CHILD_ID
$exe = $env:KURUMI_AGENT_EXE
$svc = New-Object -ComObject Schedule.Service
$svc.Connect()
$folder = $svc.GetFolder("\")
$def = $svc.NewTask(0)
$def.Settings.AllowDemandStart = $true
$def.Settings.ExecutionTimeLimit = "PT0S"
$def.Settings.DisallowStartIfOnBatteries = $false
$def.Settings.StopIfGoingOnBatteries = $false
$action = $def.Actions.Create(0)
$action.Path = $exe
$action.Arguments = "--input-agent --only-child-session"
$user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
$name = "Kurumi-Agent-" + [guid]::NewGuid().ToString("N")
# CREATE only; interactive user, no password, no triggers.
$task = $folder.RegisterTaskDefinition($name, $def, 2, $user, $null, 3)
try {
    # TASK_RUN_USE_SESSION_ID targets the child, not the console.
    $null = $task.RunEx($null, 4, $sid, $null)
} finally {
    $folder.DeleteTask($name, 0)
}
