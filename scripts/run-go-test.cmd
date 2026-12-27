@echo off
rem Make tests use the shipped ORT, never a system32 onnxruntime.dll.
copy /Y "%VOICESNAP_RUNTIME_DIR%\onnxruntime.dll" "%~dp1" >nul
copy /Y "%VOICESNAP_RUNTIME_DIR%\sherpa-onnx-c-api.dll" "%~dp1" >nul
copy /Y "%VOICESNAP_RUNTIME_DIR%\sherpa-onnx-cxx-api.dll" "%~dp1" >nul
%*
