/*
 * Copyright (c) 2024 Huawei Technologies Co., Ltd.
 * openFuyao is licensed under Mulan PSL v2.
 * You can use this software according to the terms and conditions of the Mulan PSL v2.
 * You may obtain a copy of Mulan PSL v2 at:
 *          http://license.coscl.org.cn/MulanPSL2
 * THIS SOFTWARE IS PROVIDED ON AN "AS IS" BASIS, WITHOUT WARRANTIES OF ANY KIND,
 * EITHER EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO NON-INFRINGEMENT,
 * MERCHANTABILITY OR FIT FOR A PARTICULAR PURPOSE.
 * See the Mulan PSL v2 for more details.
 */

package authutil

import (
	"github.com/golang-jwt/jwt/v4"
	"k8s.io/apiserver/pkg/authentication/user"

	"console-service/pkg/zlog"
)

// ExtractUserFromJWT extracts userinfo from token
func ExtractUserFromJWT(token string) (user.Info, error) {
	claims := jwt.MapClaims{}
	_, _, err := jwt.NewParser().ParseUnverified(token, claims)
	if err != nil {
		zlog.Errorf("Fail to parse tokenJWT: %v", err)
		return nil, err
	}

	extractedUser := user.DefaultInfo{}
	if sub, ok := claims["sub"].(string); ok {
		extractedUser.Name = sub
	}
	if aud, ok := claims["aud"].(string); ok && extractedUser.Name == "" {
		extractedUser.Name = aud
	}

	if groups, ok := claims["groups"]; ok {
		extractedUser.Groups = normalizeGroups(groups)
	}

	return &extractedUser, nil
}

func normalizeGroups(raw interface{}) []string {
	switch v := raw.(type) {
	case []interface{}:
		groups := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				groups = append(groups, s)
			}
		}
		return groups
	case []string:
		return v
	case string:
		return []string{v}
	default:
		return nil
	}
}
