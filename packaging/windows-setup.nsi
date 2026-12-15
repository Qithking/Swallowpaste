; Swallowpaste Windows 标准安装器（NSIS MUI2 向导式安装）
; 由 CI 或本地 makensis 编译，参数经 -D 注入（命令行定义优先，脚本内守卫缺省值）：
;   -DAPPVERSION=x.y.z(-suffix)    显示用版本号（缺省 0.0.0）
;   -DFILEVERSION=x.y.z.w          安装器文件属性版本号（可选，仅版本可解析为数字三段时传入）
;   -DEXEFILE=path                 待打包的应用主程序 swallowpaste.exe
;   -DNOTICESFILE=path             第三方声明文件（可选，存在时打包）
;   -DOUTFILE=path                 安装器输出路径
; 注意：图标等相对路径相对于 makensis 的当前工作目录（仓库根）运行。

!include "MUI2.nsh"

; ---------- 注入参数守卫 ----------
!ifndef APPVERSION
  !define APPVERSION "0.0.0"
!endif
!ifndef EXEFILE
  !error "缺少 -DEXEFILE：请指定待打包的 swallowpaste.exe 路径"
!endif
!ifndef OUTFILE
  !define OUTFILE "swallowpaste-setup.exe"
!endif

; ---------- 应用元信息（与 nsgo.yaml 保持一致） ----------
!define APPNAME   "Swallowpaste"
!define APPID     "dev.thking.swallowpaste"
!define APPEXE    "swallowpaste.exe"
!ifndef APPICON
  !define APPICON   "assets/app-icon.ico"
!endif
!define PUBLISHER "thking"
; per-user 卸载注册表键（Windows「设置-应用」里的卸载入口）
!define UNINSTKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APPID}"

Name "${APPNAME}"
OutFile "${OUTFILE}"
Unicode true
ManifestDPIAware true
; per-user 安装：只写 HKCU，不请求管理员权限
RequestExecutionLevel user

; 默认安装目录；曾安装过则复用上次目录（读卸载注册表键记忆）
InstallDir "$LOCALAPPDATA\Programs\${APPNAME}"
InstallDirRegKey HKCU "${UNINSTKEY}" "InstallLocation"

; LZMA 固实压缩，减小安装包体积
SetCompressor /SOLID lzma

; ---------- 安装器 / 卸载器图标 ----------
!define MUI_ICON   "${APPICON}"
!define MUI_UNICON "${APPICON}"

; ---------- 完成页：可选直接运行应用；中途取消弹确认 ----------
!define MUI_FINISHPAGE_RUN     "$INSTDIR\${APPEXE}"
!define MUI_FINISHPAGE_RUN_TEXT "$(LangRunApp)"
!define MUI_ABORTWARNING

; ---------- 安装向导页面：欢迎 → 目录 → 安装 → 完成 ----------
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

; ---------- 卸载向导页面：确认 → 卸载 ----------
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

; ---------- 语言（首个为默认，安装时跟随系统语言自动选择） ----------
!insertmacro MUI_LANGUAGE "SimpChinese"
!insertmacro MUI_LANGUAGE "English"

; 完成页运行文案（必须在 MUI_LANGUAGE 之后按语言逐一定义）
LangString LangRunApp ${LANG_SIMPCHINESE} "运行 ${APPNAME}"
LangString LangRunApp ${LANG_ENGLISH}    "Run ${APPNAME}"

; ---------- 版本信息（写入安装器文件属性；仅传入四段数字版本时启用） ----------
!ifdef FILEVERSION
  VIProductVersion "${FILEVERSION}"
  VIAddVersionKey /LANG=1033 "ProductName"     "${APPNAME}"
  VIAddVersionKey /LANG=1033 "FileDescription" "${APPNAME} Installer"
  VIAddVersionKey /LANG=1033 "FileVersion"     "${FILEVERSION}"
  VIAddVersionKey /LANG=1033 "ProductVersion"  "${APPVERSION}"
  VIAddVersionKey /LANG=1033 "CompanyName"     "${PUBLISHER}"
!endif

; ---------- 安装/卸载前：强杀正在运行的实例（避免文件占用） ----------
; 必须带 /F：托盘常驻应用收到温和 WM_CLOSE 只会收起面板不退出（r82 根因），
; 进程不退则安装文件被锁，静默模式下 File 直接中止且无重试对话框。
; 强杀安全：历史库为单行 UPDATE 原子写盘、中断重启可续。
Function .onInit
  nsExec::Exec 'taskkill /F /IM "${APPEXE}"'
  Sleep 300
FunctionEnd

Function un.onInit
  nsExec::Exec 'taskkill /F /IM "${APPEXE}"'
  Sleep 300
FunctionEnd

; ---------- 安装 ----------
Section "Install"
  SetOutPath "$INSTDIR"
  File "${EXEFILE}"
!ifdef NOTICESFILE
  File /oname=THIRD_PARTY_NOTICES.txt "${NOTICESFILE}"
!endif

  ; 开始菜单：应用快捷方式 + 卸载入口
  CreateDirectory "$SMPROGRAMS\${APPNAME}"
  CreateShortCut "$SMPROGRAMS\${APPNAME}\${APPNAME}.lnk" "$INSTDIR\${APPEXE}"
  CreateShortCut "$SMPROGRAMS\${APPNAME}\Uninstall ${APPNAME}.lnk" "$INSTDIR\uninstall.exe"

  ; 桌面快捷方式
  CreateShortCut "$DESKTOP\${APPNAME}.lnk" "$INSTDIR\${APPEXE}"

  ; 卸载程序
  WriteUninstaller "$INSTDIR\uninstall.exe"

  ; 「设置-应用」卸载信息（HKCU per-user）
  WriteRegStr   HKCU "${UNINSTKEY}" "DisplayName"     "${APPNAME}"
  WriteRegStr   HKCU "${UNINSTKEY}" "DisplayVersion"  "${APPVERSION}"
  WriteRegStr   HKCU "${UNINSTKEY}" "Publisher"       "${PUBLISHER}"
  WriteRegStr   HKCU "${UNINSTKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr   HKCU "${UNINSTKEY}" "DisplayIcon"     '"$INSTDIR\${APPEXE}"'
  WriteRegStr   HKCU "${UNINSTKEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoRepair" 1

  ; 静默安装（应用内更新 /S）无完成页「运行」按钮：装完直接启动新版本；
  ; 向导模式交给完成页 MUI_FINISHPAGE_RUN，避免双开
  IfSilent 0 skip_launch
  Exec "$INSTDIR\${APPEXE}"
skip_launch:
SectionEnd

; ---------- 卸载（保留用户数据目录：历史库等） ----------
Section "Uninstall"
  ; 快捷方式
  Delete "$DESKTOP\${APPNAME}.lnk"
  Delete "$SMPROGRAMS\${APPNAME}\${APPNAME}.lnk"
  Delete "$SMPROGRAMS\${APPNAME}\Uninstall ${APPNAME}.lnk"
  RMDir  "$SMPROGRAMS\${APPNAME}"

  ; 程序文件（仍被占用时 NSIS 弹重试对话框）
  Delete "$INSTDIR\${APPEXE}"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
  Delete "$INSTDIR\uninstall.exe"
  RMDir  "$INSTDIR"

  ; 注册表
  DeleteRegKey HKCU "${UNINSTKEY}"
SectionEnd
