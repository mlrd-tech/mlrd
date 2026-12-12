// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

// Package aws provides wrappers and helper methods for AWS access.
package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
	"github.com/aws/aws-sdk-go-v2/feature/rds/auth"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/mlrd-tech/mlrd/mlog"
)

type Account struct {
	Profile          string
	Region           string
	ConfigFiles      []string `yaml:"config_files"`
	CredentialsFiles []string `yaml:"credentials_files"`
}

func (a *Account) Config(ctx context.Context) (aws.Config, error) {
	opts := []func(*config.LoadOptions) error{}
	if a.Region == "" { // auto-detect region if not specified
		a.AutoRegion()
	}
	if a.Region != "" { // set region if specified or auto-detect found one
		opts = append(opts, config.WithRegion(a.Region))
	}
	if a.Profile != "" {
		opts = append(opts, config.WithSharedConfigProfile(a.Profile))
	}
	if len(a.ConfigFiles) > 0 {
		opts = append(opts, config.WithSharedConfigFiles(a.ConfigFiles))
	}
	if len(a.CredentialsFiles) > 0 {
		opts = append(opts, config.WithSharedCredentialsFiles(a.CredentialsFiles))
	}
	return config.LoadDefaultConfig(ctx, opts...)
}

func (a *Account) AutoRegion() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	client := imds.New(imds.Options{})
	ec2, err := client.GetInstanceIdentityDocument(ctx, &imds.GetInstanceIdentityDocumentInput{})
	if ec2 != nil {
		a.Region = ec2.Region
	}
	mlog.Debug(mlog.INIT, "", "auto-detect AWS region: region=%v, err=%v", a.Region, err)
	return err == nil
}

// --------------------------------------------------------------------------

type RDS struct {
	Account
	IAMAuth        bool   `yaml:"iam_auth,omitempty"`
	PasswordSecret string `yaml:"password_secret,omitempty"`
}

func (r *RDS) Config(ctx context.Context, endpoint string) (aws.Config, error) {
	if r.Account.Region == "" {
		//          0         1         2   3         4   5
		// <instance>.<cluster>.us-east-1.rds.amazonaws.com
		f := strings.Split(endpoint, ".")
		if len(f) != 6 {
			mlog.Debug(mlog.INIT, "", "AWS region RDS endpoint failed: %v != 6 fields", f)
		} else {
			r.Account.Region = f[2]
			mlog.Debug(mlog.INIT, "", "AWS region from RDS endpoint: %s (%v)", r.Account.Region, f)
		}
	}
	return r.Account.Config(ctx)
}

var portRe = regexp.MustCompile(`:\d+$`)

type AuthToken struct {
	username string
	hostname string
	cfg      aws.Config
}

func NewAuthToken(username, hostname string, cfg aws.Config) AuthToken {
	// RDS auth tokens require the :3306 suffix
	if !portRe.MatchString(hostname) {
		hostname += ":3306"
	}

	return AuthToken{
		username: username,
		hostname: hostname,
		cfg:      cfg,
	}
}

func (a AuthToken) Password(ctx context.Context) (string, error) {
	return auth.BuildAuthToken(
		ctx,
		a.hostname,
		a.cfg.Region,
		a.username,
		a.cfg.Credentials,
	)
}

type Secret struct {
	name   string
	client *secretsmanager.Client
}

func NewSecret(name string, cfg aws.Config) Secret {
	return Secret{
		name:   name,
		client: secretsmanager.NewFromConfig(cfg),
	}
}

func (s Secret) Password(ctx context.Context) (string, error) {
	input := &secretsmanager.GetSecretValueInput{
		SecretId:     aws.String(s.name),
		VersionStage: aws.String("AWSCURRENT"),
	}

	sv, err := s.client.GetSecretValue(ctx, input)
	if err != nil {
		return "", fmt.Errorf("Secrets Manager API error: %s", err)
	}

	if sv.SecretString == nil || *sv.SecretString == "" {
		return "", fmt.Errorf("secret string is nil or empty")
	}

	var v map[string]interface{}
	if err := json.Unmarshal([]byte(*sv.SecretString), &v); err != nil {
		return "", fmt.Errorf("cannot decode secret string as map[string]string: %s", err)
	}
	if v == nil {
		return "", fmt.Errorf("secret value is 'null' literal")
	}

	password, ok := v["password"].(string)
	if !ok {
		return "", fmt.Errorf("password not a string")
	}
	return password, nil
}
