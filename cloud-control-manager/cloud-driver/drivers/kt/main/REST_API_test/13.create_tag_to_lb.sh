#!/bin/bash
source ./1.export.env

echo "### OS_LB_API - Creatge Tag to LB"
echo "curl -v $OS_LB_API?command=createTag&loadbalancerid=41268&tag=123.0.0.0"

curl -v -H "X-Auth-Token: $OS_TOKEN" $OS_LB_API?command=createTag&loadbalancerid=41268&tag=123.0.0.0&response=json

# &response=json is optional.

echo -e "\n"
