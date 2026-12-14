# export CONN_CONFIG=ncp-korea1-config
# export CONN_CONFIG=ncp-korea2-config
export CONN_CONFIG=ncp-singapore4-config
# export CONN_CONFIG=ncp-singapore5-config
# export CONN_CONFIG=ncp-japan4-config
# export CONN_CONFIG=ncp-japan5-config

# Ubuntu 18.04 image(for Korea1)
export IMAGE_NAME=SW.VSVR.OS.LNX64.UBNTU.SVR1804.B050
# also supports ncp-singapore4-config
# also supports ncp-japan4-config

# vCPU: 4, Mem: 8192MB
export SPEC_NAME=SVR.VSVR.HICPU.C004.M008.NET.SSD.B050.G002
# also supports ncp-singapore4-config
# also supports ncp-japan4-config

./ncp-full_test.sh
