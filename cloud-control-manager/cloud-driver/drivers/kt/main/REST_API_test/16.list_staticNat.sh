#!/bin/bash
source ./1.export.env

echo "### OS_LB_API - LB List"
echo "curl -v $OS_LB_API?command=listLoadBalancers&zoneid=DX-M1&response=json"
# echo "curl -v $OS_LB_API?command=listLoadBalancers&zoneid=DX-M1&response=json"

curl -v -H "X-Auth-Token: $OS_TOKEN" $OS_LB_API?command=listLoadBalancers

# curl -v -H "X-Auth-Token: $OS_TOKEN" $OS_LB_API?command=listLoadBalancers&zoneid=DX-M1&response=json
# Same result
# => &response=json is optional.

echo -e "\n"
