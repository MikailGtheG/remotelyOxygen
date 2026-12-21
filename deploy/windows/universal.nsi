Unicode true
!include "WinVer.nsh"
!include "x64.nsh"
!include "FileFunc.nsh"
Name "remotelyOxygen"
OutFile "..\..\dist\remotelyOxygen-Setup.exe"
RequestExecutionLevel admin
SilentInstall silent
SetCompress off
CRCCheck force
ManifestSupportedOS all

Section
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  ${GetParameters} $0
  StrLen $2 $CMDLINE
  IntCmp $2 1000 error +1 error
  ClearErrors
  ${If} ${AtLeastWin10}
  ${AndIf} ${RunningX64}
    File "/oname=modern.exe" "..\..\dist\remotelyOxygen-Modern.exe"
    ExecWait '"$PLUGINSDIR\modern.exe" $0' $1
  ${Else}
    File "/oname=oxygen-legacy-agent.exe" "..\..\dist\oxygen-legacy-agent-windows-386.exe"
    ExecWait '"$PLUGINSDIR\oxygen-legacy-agent.exe" $0' $1
  ${EndIf}
  IfErrors error
  SetErrorLevel $1
  Quit
error:
  SetErrorLevel 1
SectionEnd
